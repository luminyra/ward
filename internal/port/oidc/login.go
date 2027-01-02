package oidc

import (
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"uuid"

	"github.com/luminyra/trans"
	"github.com/luminyra/ward/internal/application/accounts"
	"github.com/luminyra/ward/internal/application/sessions"
	"github.com/luminyra/ward/internal/domain/app"
	"github.com/luminyra/ward/internal/port/rpc"
)

// The steps of the login page.
const (
	stepIdentify = "identify"
	stepCode     = "code"
	stepFactor   = "factor"
	// stepOwnPassword replaces a temporary password with the user's own.
	stepOwnPassword = "own_password"
)

// loginRequest reads the authorization request that the login page's URL
// carries. It answers and returns nil if there is none to sign in for.
func (p *Provider) loginRequest(w http.ResponseWriter, r *http.Request) *request {
	req, refused, err := p.parse(r.Context(), r.URL.Query())
	switch {
	case err != nil:
		p.failPage(w, r, err)
	case req == nil:
		p.unanswerable(w, r)
	case refused != nil:
		p.refuse(w, r, req, *refused)
	default:
		return req
	}
	return nil
}

// newView is the login page of a request at its first step.
func (p *Provider) newView(r *http.Request, req *request) view {
	v := view{
		Step: stepIdentify, App: req.app.Name(), AppID: req.app.ID().String(), Action: p.issuer + loginPath + "?" + req.query.Encode(),
		Identifier: req.query.Get("login_hint"),
		Password:   req.app.SignsIn(app.Password), Code: req.app.SignsIn(app.Code),
		// The browser uses passkeys only of the page's own domain.
		Passkey: slices.Contains(req.app.PasskeyOriginsWith(p.origin), p.origin),
	}
	// A registered client's user is asked first, on a page that says it.
	if req.client == nil {
		v.ReturnsTo = returnsTo(req.query.Get("redirect_uri"))
	}
	v.InviteOnly = !req.query.Has("link") && req.app.Admission() == app.InviteOnly
	v.Closed = !req.query.Has("link") && signUpClosed(req.app)
	p.offer(r, req, &v)
	if v.Password {
		v.ForgotURL = p.issuer + forgotPath + "?" + req.query.Encode()
		if signsUp(req.app) && !req.query.Has("link") {
			v.SignUpURL = p.issuer + signUpPath + "?" + req.query.Encode()
		}
	}
	return v
}

// returnsTo names the host of a redirect URI, or "" for a native app's.
func returnsTo(uri string) string {
	u, err := url.Parse(uri)
	if err != nil || u.Scheme != "https" && u.Scheme != "http" {
		return ""
	}
	return u.Host
}

func (p *Provider) loginPage(w http.ResponseWriter, r *http.Request) {
	if req := p.loginRequest(w, r); req != nil {
		p.render(w, r, http.StatusOK, p.newView(r, req))
	}
}

// login takes the forms of the login page. A sign-in that succeeds sets the
// browser's sign-on and goes back to the authorization request.
func (p *Provider) login(w http.ResponseWriter, r *http.Request) {
	if !p.posted(w, r) {
		return
	}
	req := p.loginRequest(w, r)
	if req == nil {
		return
	}
	ctx := sessions.ForSignOn(r.Context())
	form := r.PostForm
	v := p.newView(r, req)
	v.Identifier = strings.TrimSpace(form.Get("identifier"))
	v.ChallengeID = form.Get("challenge_id")

	var (
		tokens sessions.Tokens
		err    error
	)
	switch action := form.Get("action"); action {
	case "password":
		tokens, err = p.SignIns.Login(ctx, sessions.Credentials{AppID: req.app.ID(), Identifier: v.Identifier, Password: form.Get("password")})
	case "send_code":
		sent, sendErr := p.SignIns.SendCode(ctx, req.app.ID(), v.Identifier)
		if sendErr != nil {
			p.renderError(w, r, v, sendErr)
			return
		}
		v.Step, v.ChallengeID = stepCode, sent.ChallengeID.String()
		p.render(w, r, http.StatusOK, v)
		return
	case "code":
		v.Step = stepCode
		// A sign-in in order to connect a provider makes no account.
		tokens, err = p.SignIns.SignInWithCode(ctx, sessions.CodeCredentials{
			AppID: req.app.ID(), ChallengeID: v.ChallengeID, Code: strings.TrimSpace(form.Get("code")),
			InviteCode: form.Get("invite_code"), ExistingOnly: req.query.Has("link"),
		})
		if errors.Is(err, sessions.ErrNoAccount) {
			p.turnAway(w, r, v, "page/no_account_for", "identifier", v.Identifier)
			return
		}
	case "factor":
		v.Step = stepFactor
		tokens, err = p.SignIns.VerifyFactor(ctx, sessions.FactorCredentials{
			AppID: req.app.ID(), ChallengeID: v.ChallengeID, Code: form.Get("code"),
		})
	case "own_password":
		p.ownPassword(w, r, req, v)
		return
	case "passkey_begin":
		p.beginPasskey(w, r, req.app.ID())
		return
	case "passkey":
		tokens, err = p.SignIns.SignInWithPasskey(ctx, sessions.PasskeyCredentials{
			AppID: req.app.ID(), ChallengeID: v.ChallengeID, Credential: []byte(form.Get("credential")),
		})
	case "provider":
		p.leave(w, r, req, form.Get("provider"), uuid.UUID{})
		return
	case "connect":
		p.connect(w, r, req, form.Get("provider"), form.Get("user"))
		return
	case "link_held", "skip_link":
		p.answerHeld(w, r, req, action == "link_held", form.Get("user"), form.Get("held"))
		return
	case "not_now":
		p.decline(w, r, req)
		return
	case "sign_up_held":
		p.signUpHeld(w, r, req, v)
		return
	default:
		p.errorPage(w, r, http.StatusBadRequest, "page/invalid_request")
		return
	}
	p.finish(w, r, req, v, tokens, err)
}

// finish answers a sign-in that was tried from the page v: with why it
// failed, with the second step it needs, or signed on.
func (p *Provider) finish(w http.ResponseWriter, r *http.Request, req *request, v view, tokens sessions.Tokens, err error) {
	switch {
	case err != nil:
		p.renderError(w, r, v, err)
	case tokens.SecondFactor != nil:
		v.Step, v.ChallengeID = stepFactor, tokens.SecondFactor.ChallengeID.String()
		p.render(w, r, http.StatusOK, v)
	case tokens.NewPassword != "":
		v.Step, v.Token = stepOwnPassword, tokens.NewPassword
		p.render(w, r, http.StatusOK, v)
	default:
		p.signedOn(w, r, req, tokens)
	}
}

// ownPassword sets the password that a user chose in place of a temporary one,
// and has them sign in with it.
func (p *Provider) ownPassword(w http.ResponseWriter, r *http.Request, req *request, v view) {
	v.Step, v.Token = stepOwnPassword, r.PostForm.Get("token")
	password := r.PostForm.Get("password")
	if password != r.PostForm.Get("repeat_password") {
		p.reject(w, r, v, "page/password_mismatch")
		return
	}
	err := p.Accounts.ResetPassword(r.Context(), accounts.PasswordReset{AppID: req.app.ID(), Token: v.Token, Password: password})
	if err != nil {
		if problem, _ := p.problem(err); problem.Reason == invalidLink {
			v.Step = stepIdentify
		}
		p.renderError(w, r, v, err)
		return
	}
	v.Step = stepIdentify
	v.Message = p.say("page/own_password_set")
	p.render(w, r, http.StatusOK, v)
}

// signedOn gives the browser the sign-on of a sign-in that succeeded, and
// goes back to the authorization request.
func (p *Provider) signedOn(w http.ResponseWriter, r *http.Request, req *request, tokens sessions.Tokens) {
	// The cookie lasts as long as the sign-on may, idle or not, so that
	// signing out still finds what was started from it.
	signOn, err := p.SignIns.ReplaceSignOn(r.Context(), req.app, p.signOnToken(r, req.app), tokens.RefreshToken)
	if err != nil {
		p.failPage(w, r, err)
		return
	}
	p.keep(w, req.app, tokens.RefreshToken, signOn.ExpiresAt())
	// Whoever signed in is asked before an identity that waits in this browser
	// becomes theirs: it may not be.
	if f, token := p.held(r, req.app); f != nil && req.expects(signOn.UserID()) {
		p.askToLink(w, r, req, signOn.UserID(), f, token)
		return
	}
	seeOther(w, p.signedIn(req))
}

// turnAway goes back to the first step of the login page, saying by the key of
// a message why the account asked for is not here.
func (p *Provider) turnAway(w http.ResponseWriter, r *http.Request, v view, key string, args ...any) {
	v.Step = stepIdentify
	v.Error = p.say(key, args...)
	p.render(w, r, http.StatusBadRequest, v)
}

// renderError shows the page again with why its form failed, back at the
// first step of signing in when this one is over.
func (p *Provider) renderError(w http.ResponseWriter, r *http.Request, v view, err error) {
	problem, localized := p.problem(err)
	if problem.Status >= http.StatusInternalServerError {
		p.Logger.ErrorContext(r.Context(), "request failed", "path", r.URL.Path, "error", err)
	}
	// The sign-in waiting for a second factor, or the passkey challenge, is
	// gone, or the code is used: only the start can help.
	if slices.Contains([]string{"SIGN_IN_EXPIRED", "INVALID_PASSKEY", "ACCOUNT_DISABLED"}, problem.Reason) {
		v.Step = stepIdentify
	}
	if v.Step == stepCode && strings.HasPrefix(problem.Reason, "INVITE_") {
		v.Step = stepIdentify
		v.Message = p.say("page/request_another_code")
	}
	v.Error = localized
	p.render(w, r, problem.Status, v)
}

// problem returns what the browser may see of err, and its message.
func (p *Provider) problem(err error) (*trans.Problem, words) {
	err = rpc.Public(err)
	problem := trans.Public(err)
	message := words{}
	for _, language := range p.Messages.Languages() {
		message[language] = trans.LocalizeProblem(p.Messages, language, problem, err).Message
	}
	return problem, message
}

// beginPasskey answers the page's script with the options to ask the browser
// for a passkey with.
func (p *Provider) beginPasskey(w http.ResponseWriter, r *http.Request, appID uuid.UUID) {
	asked, err := p.SignIns.BeginPasskey(r.Context(), appID)
	if err != nil {
		problem, message := p.problem(err)
		writeJSON(w, problem.Status, map[string]string{"error": message.In(p.Messages.For(r.Header.Get("Accept-Language")))})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"challenge_id": asked.ChallengeID, "options": asked.Options})
}
