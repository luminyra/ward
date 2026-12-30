package oidc

import (
	"errors"
	"net/http"
	"net/url"
	"strings"
	"uuid"

	"github.com/luminyra/ward/internal/application/accounts"
	"github.com/luminyra/ward/internal/application/sessions"
	"github.com/luminyra/ward/internal/domain/app"
	"github.com/luminyra/ward/internal/domain/session"
	"github.com/luminyra/ward/internal/domain/user"
)

// Pages gives the links of emails that open the account pages of ward at
// issuer.
func Pages(issuer string) accounts.Pages {
	paths := map[user.Purpose]string{user.VerifyEmail: verifyPath, user.ResetPassword: resetPath, user.ChangeEmail: confirmPath}
	return func(appID uuid.UUID, purpose user.Purpose) app.Link {
		return app.Link(strings.TrimSuffix(issuer, "/") + paths[purpose] + "?" + url.Values{"client_id": {appID.String()}}.Encode())
	}
}

// signUpClosed reports whether only the operator makes accounts of the app.
func signUpClosed(a *app.App) bool {
	return a.Admission() == app.Closed || !a.TakesSignUps()
}

// signsUp reports whether the sign-up page can make accounts of the app.
func signsUp(a *app.App) bool {
	return a.Admission() != app.Closed && a.SignsIn(app.Password) && (a.SignsUp(user.EmailKind) || a.SignsUp(user.UsernameKind))
}

// posted reports whether the request is a form that a page of ward's own
// posted, and reads it; otherwise it answers. Only those may sign a browser in
// or change an account, or another site could do it to its visitor.
func (p *Provider) posted(w http.ResponseWriter, r *http.Request) bool {
	if !p.sameOrigin(r) {
		p.errorPage(w, r, http.StatusForbidden, "page/invalid_request")
		return false
	}
	if err := parseForm(w, r); err != nil {
		p.errorPage(w, r, http.StatusBadRequest, "page/invalid_request")
		return false
	}
	return true
}

// done says that the page's work is over, by the key of its message.
func (p *Provider) done(w http.ResponseWriter, r *http.Request, v view, key string) {
	message := p.say(key, "app", v.App, "identifier", v.Identifier)
	p.render(w, r, http.StatusOK, view{Step: stepMessage, Title: v.Title, App: v.App, AppID: v.AppID, Message: message, BackURL: v.BackURL})
}

// reject shows the form again with why it was not taken, by the key of its
// message.
func (p *Provider) reject(w http.ResponseWriter, r *http.Request, v view, key string) {
	v.Error = p.say(key)
	p.render(w, r, http.StatusBadRequest, v)
}

// signUpView is the sign-up page of an authorization request.
func (p *Provider) signUpView(w http.ResponseWriter, r *http.Request) (*request, view) {
	req := p.loginRequest(w, r)
	if req == nil {
		return nil, view{}
	}
	if !signsUp(req.app) || req.query.Has("link") {
		p.errorPage(w, r, http.StatusBadRequest, "page/invalid_request")
		return nil, view{}
	}
	label := "page/email"
	switch email, username := req.app.SignsUp(user.EmailKind), req.app.SignsUp(user.UsernameKind); {
	case email && username:
		label = "page/email_or_username"
	case username:
		label = "page/username"
	}
	query := "?" + req.query.Encode()
	v := view{
		InviteOnly: req.app.Admission() == app.InviteOnly, Step: stepSignUp, Title: "page/sign_up_title", App: req.app.Name(), AppID: req.app.ID().String(), IdentifierLabel: label,
		Action: p.issuer + signUpPath + query, BackURL: p.issuer + loginPath + query,
	}
	// Signing up signs on as signing in does, which links who waits.
	v.Linking = p.waiting(r, req)
	return req, v
}

func (p *Provider) signUpPage(w http.ResponseWriter, r *http.Request) {
	if req, v := p.signUpView(w, r); req != nil {
		p.render(w, r, http.StatusOK, v)
	}
}

// signUp registers an account. One with a username signs straight in; one
// with an address is told to read its mail, which says the same whether or
// not the address already had an account.
func (p *Provider) signUp(w http.ResponseWriter, r *http.Request) {
	if !p.posted(w, r) {
		return
	}
	req, v := p.signUpView(w, r)
	if req == nil {
		return
	}
	v.Identifier = strings.TrimSpace(r.PostForm.Get("identifier"))
	password := r.PostForm.Get("password")
	if password != r.PostForm.Get("repeat_password") {
		p.reject(w, r, v, "page/password_mismatch")
		return
	}
	registration := accounts.Registration{AppID: req.app.ID(), Password: password, InviteCode: r.PostForm.Get("invite_code")}
	// An app that signs up both tells an address by its @.
	byName := req.app.SignsUp(user.UsernameKind) && (!req.app.SignsUp(user.EmailKind) || !strings.Contains(v.Identifier, "@"))
	if byName {
		registration.Username = v.Identifier
	} else {
		registration.Email = v.Identifier
	}
	if err := p.Accounts.Register(r.Context(), registration); err != nil {
		p.renderError(w, r, v, err)
		return
	}
	if !byName {
		p.done(w, r, v, "page/check_email")
		return
	}
	tokens, err := p.SignIns.Login(sessions.ForSignOn(r.Context()), sessions.Credentials{
		AppID: req.app.ID(), Identifier: v.Identifier, Password: password,
	})
	if err != nil {
		login := p.newView(r, req)
		login.Identifier = v.Identifier
		p.renderError(w, r, login, err)
		return
	}
	p.signedOn(w, r, req, tokens)
}

// forgotView is the page that asks for a reset link.
func (p *Provider) forgotView(w http.ResponseWriter, r *http.Request) (*request, view) {
	req := p.loginRequest(w, r)
	if req == nil {
		return nil, view{}
	}
	if !req.app.SignsIn(app.Password) {
		p.errorPage(w, r, http.StatusBadRequest, "page/invalid_request")
		return nil, view{}
	}
	query := "?" + req.query.Encode()
	return req, view{
		Step: stepForgot, Title: "page/forgot_title", App: req.app.Name(), AppID: req.app.ID().String(),
		Action: p.issuer + forgotPath + query, BackURL: p.issuer + loginPath + query,
	}
}

func (p *Provider) forgotPage(w http.ResponseWriter, r *http.Request) {
	if req, v := p.forgotView(w, r); req != nil {
		p.render(w, r, http.StatusOK, v)
	}
}

func (p *Provider) forgot(w http.ResponseWriter, r *http.Request) {
	if !p.posted(w, r) {
		return
	}
	req, v := p.forgotView(w, r)
	if req == nil {
		return
	}
	v.Identifier = strings.TrimSpace(r.PostForm.Get("email"))
	if err := p.Accounts.RequestPasswordReset(r.Context(), req.app.ID(), v.Identifier); err != nil {
		p.renderError(w, r, v, err)
		return
	}
	p.done(w, r, v, "page/reset_sent")
}

// The pages that emails link to.
var (
	resetView   = view{Step: stepReset, Title: "page/reset_title"}
	verifyView  = view{Step: stepVerify, Title: "page/verify_title"}
	confirmView = view{Step: stepConfirm, Title: "page/confirm_title"}
)

// linkView completes v for the app that the URL names, or answers and returns
// nil.
func (p *Provider) linkView(w http.ResponseWriter, r *http.Request, path string, v view) (*app.App, view) {
	a, err := p.client(r.Context(), r.URL.Query().Get("client_id"))
	switch {
	case err != nil:
		p.failPage(w, r, err)
	case a == nil:
		p.errorPage(w, r, http.StatusBadRequest, "page/invalid_request")
	default:
		v.App, v.AppID = a.Name(), a.ID().String()
		v.Action = p.issuer + path + "?" + url.Values{"client_id": {a.ID().String()}}.Encode()
		return a, v
	}
	return nil, view{}
}

// linked opens a page that an email links to. Its work waits for the form to
// be posted, since mail scanners open links too.
func (p *Provider) linked(path string, page view) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		a, v := p.linkView(w, r, path, page)
		if a == nil {
			return
		}
		v.Token = r.URL.Query().Get("token")
		p.render(w, r, http.StatusOK, v)
	}
}

// submitted is linkView for the form of a linked page.
func (p *Provider) submitted(w http.ResponseWriter, r *http.Request, path string, page view) (*app.App, view) {
	if !p.posted(w, r) {
		return nil, view{}
	}
	a, v := p.linkView(w, r, path, page)
	v.Token = r.PostForm.Get("token")
	return a, v
}

// linkError shows why the work of a link failed, without its form once the
// link is no good.
func (p *Provider) linkError(w http.ResponseWriter, r *http.Request, v view, err error) {
	if problem, _ := p.problem(err); problem.Reason == invalidLink {
		v.Step = stepMessage
	}
	p.renderError(w, r, v, err)
}

// invalidLink is the reason of a link that is unknown, used or expired.
const invalidLink = "INVALID_TOKEN"

func (p *Provider) reset(w http.ResponseWriter, r *http.Request) {
	a, v := p.submitted(w, r, resetPath, resetView)
	if a == nil {
		return
	}
	password := r.PostForm.Get("password")
	if password != r.PostForm.Get("repeat_password") {
		p.reject(w, r, v, "page/password_mismatch")
		return
	}
	err := p.Accounts.ResetPassword(r.Context(), accounts.PasswordReset{AppID: a.ID(), Token: v.Token, Password: password})
	if err != nil {
		p.linkError(w, r, v, err)
		return
	}
	p.done(w, r, v, "page/password_set")
}

// verify verifies an address, and offers a new link for one that is no good.
func (p *Provider) verify(w http.ResponseWriter, r *http.Request) {
	a, v := p.submitted(w, r, verifyPath, verifyView)
	if a == nil {
		return
	}
	if r.PostForm.Get("action") == "resend" {
		v.Step, v.Identifier = stepResend, strings.TrimSpace(r.PostForm.Get("email"))
		if err := p.Accounts.ResendVerificationEmail(r.Context(), a.ID(), v.Identifier); err != nil {
			p.renderError(w, r, v, err)
			return
		}
		p.done(w, r, v, "page/verify_sent")
		return
	}
	link, ok := p.mailedLink(w, r, a, v)
	if !ok {
		return
	}
	discard := r.PostForm.Get("action") == "discard"
	if err := p.Accounts.VerifyEmail(r.Context(), accounts.EmailVerification{MailedLink: link, Discard: discard}); err != nil {
		if problem, _ := p.problem(err); problem.Reason == invalidLink {
			v.Step = stepResend
		}
		p.renderError(w, r, v, err)
		return
	}
	if discard {
		p.done(w, r, v, "page/taken_over")
		return
	}
	p.done(w, r, v, "page/verified")
}

// mailedLink is what the form of a linked page says of the link and of whose
// it is: the password typed, or whom the browser is signed on as. It answers
// and returns false when that cannot be told.
func (p *Provider) mailedLink(w http.ResponseWriter, r *http.Request, a *app.App, v view) (accounts.MailedLink, bool) {
	link := accounts.MailedLink{AppID: a.ID(), Token: v.Token, Password: r.PostForm.Get("password")}
	signOn, err := p.SignIns.SignOn(r.Context(), a, p.signOnToken(r, a))
	switch {
	case err == nil:
		link.SignedInAs = signOn.UserID()
	case !errors.Is(err, session.ErrInvalidToken):
		p.failPage(w, r, err)
		return link, false
	}
	return link, true
}

func (p *Provider) confirmEmail(w http.ResponseWriter, r *http.Request) {
	a, v := p.submitted(w, r, confirmPath, confirmView)
	if a == nil {
		return
	}
	link, ok := p.mailedLink(w, r, a, v)
	if !ok {
		return
	}
	if err := p.Accounts.ConfirmEmailChange(r.Context(), link); err != nil {
		p.linkError(w, r, v, err)
		return
	}
	p.done(w, r, v, "page/email_changed")
}
