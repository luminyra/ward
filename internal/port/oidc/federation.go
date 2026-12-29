package oidc

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"uuid"

	"github.com/luminyra/ward/internal/application/accounts"
	"github.com/luminyra/ward/internal/application/admission"
	"github.com/luminyra/ward/internal/application/federation"
	"github.com/luminyra/ward/internal/application/sessions"
	"github.com/luminyra/ward/internal/domain/app"
	"github.com/luminyra/ward/internal/domain/identity"
	"github.com/luminyra/ward/internal/domain/session"
	"github.com/luminyra/ward/internal/domain/user"
)

// The cookies of a sign-in with a provider hold the token of its flow: one of
// its own while the browser is at the provider, so that tabs do not undo each
// other's, and one for each pool while an identity waits to be linked. A flow
// is taken only by the browser that has its token, so that no one can hand
// their own to someone else.
func flowCookie(token string) string { return "ward_flow_" + mark(token) }

// mark tells one flow's token from another's without giving it away.
func mark(token string) string {
	digest := identity.Digest(token)
	return hex.EncodeToString(digest[:8])
}

func linkCookie(a *app.App) string { return "ward_link_" + a.PoolID().String() }

// inWeChat reports a browser that is WeChat's own, where WeChat signs users
// in with an Official Account rather than a QR code.
func inWeChat(r *http.Request) bool { return strings.Contains(r.UserAgent(), "MicroMessenger") }

// offer adds to the login page the providers of the app, but for the one whose
// identity waits, and who that is. One being connected is offered too, to sign
// in to an account that has it already. A WeChat provider is offered where
// one of its WeChat apps works: its Official Account inside WeChat, its
// website app elsewhere.
func (p *Provider) offer(r *http.Request, req *request, v *view) {
	v.Linking = p.waiting(r, req)
	// A request to connect one comes here for a sign-in first.
	connecting := req.query.Get("link")
	for _, provider := range req.app.Providers() {
		if !p.offers(r, req.app, provider.ID) {
			continue
		}
		offered := choice{ID: provider.ID, Name: provider.Name}
		if provider.ID == connecting {
			v.Provider = offered
		}
		if v.Linking == nil || v.Linking.ID != provider.ID {
			v.Providers = append(v.Providers, offered)
		}
	}
	if v.Linking != nil && v.Identifier == "" {
		v.Identifier = v.Linking.Email
	}
}

// offers reports whether the login page would offer the app's provider id in
// this browser.
func (p *Provider) offers(r *http.Request, a *app.App, id string) bool {
	provider, ok := a.Provider(id)
	return ok && (!provider.IsWeChat() || provider.WeChatVariant(inWeChat(r)) != "")
}

// held returns the flow whose identity waits to be linked in this browser, and
// its token, or nil. An app without the provider neither says so nor links it,
// though its pool is that of one with it.
func (p *Provider) held(r *http.Request, a *app.App) (*identity.Flow, string) {
	c, err := r.Cookie(p.named(linkCookie(a), "", 0).Name)
	if err != nil {
		return nil, ""
	}
	f, err := p.Federation.Held(r.Context(), c.Value)
	if err != nil {
		if !errors.Is(err, identity.ErrNoFlow) {
			p.Logger.ErrorContext(r.Context(), "reading a waiting identity", "error", err)
		}
		return nil, ""
	}
	if provider, ok := a.Provider(f.Provider); !ok || provider.Issuer != f.External.Issuer {
		return nil, ""
	}
	return f, c.Value
}

// waiting is what a page says of the identity that waits, or nil. A WeChat
// user may also have a new account made, but not by a request to connect
// them to an account.
func (p *Provider) waiting(r *http.Request, req *request) *linking {
	f, _ := p.held(r, req.app)
	if f == nil {
		return nil
	}
	provider, _ := req.app.Provider(f.Provider)
	return &linking{
		ID: provider.ID, Name: provider.Name, Email: f.External.Email,
		SignUp: req.app.Admission() != app.Closed && !req.query.Has("link") && (provider.SignsUpWithoutAddress() || req.app.Admission() == app.InviteOnly && f.External.EmailVerified && req.app.SignsUp(user.EmailKind)),
	}
}

// signUpHeld makes a new account for the WeChat user who waits, at their
// asking, and signs it on.
func (p *Provider) signUpHeld(w http.ResponseWriter, r *http.Request, req *request, v view) {
	f, token := p.held(r, req.app)
	if f == nil || v.Linking == nil || !v.Linking.SignUp {
		p.errorPage(w, r, http.StatusBadRequest, "page/flow_expired")
		return
	}
	http.SetCookie(w, p.named(linkCookie(req.app), "", -1))
	switch _, err := p.Federation.Release(r.Context(), token); {
	case errors.Is(err, identity.ErrNoFlow):
		// Another tab answered.
		p.errorPage(w, r, http.StatusBadRequest, "page/flow_expired")
		return
	case err != nil:
		p.failPage(w, r, err)
		return
	}
	v.Linking = nil
	signUp := p.SignIns.SignUpWithIdentity
	if provider, _ := req.app.Provider(f.Provider); !provider.SignsUpWithoutAddress() {
		signUp = p.SignIns.SignInWithIdentity
	}
	tokens, err := signUp(sessions.ForSignOn(r.Context()), sessions.IdentityCredentials{
		AppID: req.app.ID(), Identity: *f.External, InviteCode: r.PostForm.Get("invite_code"),
	})
	if errors.Is(err, session.ErrInvalidCredentials) {
		p.reject(w, r, v, "page/account_disabled")
		return
	}
	p.finish(w, r, req, v, tokens, err)
}

// askToLink asks the user who just signed in whether the identity that waits
// under the token is theirs to connect.
func (p *Provider) askToLink(w http.ResponseWriter, r *http.Request, req *request, userID uuid.UUID, f *identity.Flow, token string) {
	provider, _ := req.app.Provider(f.Provider)
	e := f.External
	p.ask(w, r, req, userID, view{
		Provider: choice{ID: provider.ID, Name: provider.Name},
		Held:     &heldIdentity{Mark: mark(token), Email: e.Email, Name: e.Name, Verified: e.Email != "" && e.EmailVerified},
	})
}

// ask shows a question about connecting a provider to the user's account.
func (p *Provider) ask(w http.ResponseWriter, r *http.Request, req *request, userID uuid.UUID, v view) {
	handle, err := p.Accounts.Handle(r.Context(), userID)
	if err != nil {
		p.failPage(w, r, err)
		return
	}
	v.Step, v.Title = stepConnect, "page/connect_title"
	v.App, v.AppID = req.app.Name(), req.app.ID().String()
	v.Identifier, v.UserID = handle, userID.String()
	v.Action = p.issuer + loginPath + "?" + req.query.Encode()
	p.render(w, r, http.StatusOK, v)
}

// confirming returns the sign-on that an answer to a question about connecting
// acts for. It answers, by starting the request over, and returns false when
// the browser has no sign-on new enough for the request.
func (p *Provider) confirming(w http.ResponseWriter, r *http.Request, req *request) (*session.Session, bool) {
	signOn, err := p.SignIns.SignOn(r.Context(), req.app, p.signOnToken(r, req.app))
	switch {
	case errors.Is(err, session.ErrInvalidToken) ||
		err == nil && (!p.recent(signOn) || !req.expects(signOn.UserID())):
		seeOther(w, p.issuer+authorizePath+"?"+req.query.Encode())
	case err != nil:
		p.failPage(w, r, err)
	default:
		return signOn, true
	}
	return nil, false
}

// answerHeld connects the identity that waits to the account signed in to, or
// forgets it, and goes on to the app. The answer counts for the account and
// the identity that the question named: if either has changed since, it asks
// anew.
func (p *Provider) answerHeld(w http.ResponseWriter, r *http.Request, req *request, yes bool, userID, shown string) {
	f, token := p.held(r, req.app)
	if f == nil {
		// It expired, or another tab answered.
		if !yes {
			seeOther(w, p.signedIn(req))
			return
		}
		p.render(w, r, http.StatusOK, view{
			Step: stepMessage, Title: "page/connect_title", App: req.app.Name(), AppID: req.app.ID().String(), ContinueURL: p.onward(req),
			Message: p.say("page/link_gone"),
		})
		return
	}
	signOn, ok := p.confirming(w, r, req)
	if !ok {
		return
	}
	if signOn.UserID().String() != userID || mark(token) != shown {
		p.askToLink(w, r, req, signOn.UserID(), f, token)
		return
	}
	if problem := p.link(w, r, req.app, signOn.UserID(), f, token, yes); problem != nil {
		p.unlinked(w, r, req, problem)
		return
	}
	seeOther(w, p.signedIn(req))
}

// link uses up the identity that waits and, on a yes, connects it, returning
// why it could not, to say.
func (p *Provider) link(w http.ResponseWriter, r *http.Request, a *app.App, userID uuid.UUID, f *identity.Flow, token string, yes bool) words {
	http.SetCookie(w, p.named(linkCookie(a), "", -1))
	switch _, err := p.Federation.Release(r.Context(), token); {
	case errors.Is(err, identity.ErrNoFlow):
		return nil // taken by another tab, which answers for it
	case err != nil:
		return p.linkProblem(r, err)
	case !yes:
		return nil
	}
	if err := p.Accounts.LinkIdentity(r.Context(), a.ID(), userID, *f.External); err != nil {
		return p.linkProblem(r, err)
	}
	return nil
}

func (p *Provider) linkProblem(r *http.Request, err error) words {
	problem, message := p.problem(err)
	if problem.Status >= http.StatusInternalServerError {
		p.Logger.ErrorContext(r.Context(), "linking an identity", "error", err)
	}
	return message
}

// unlinked says that the user is signed in, but their other account was not
// connected, and why, before going on.
func (p *Provider) unlinked(w http.ResponseWriter, r *http.Request, req *request, problem words) {
	p.render(w, r, http.StatusOK, view{
		Step: stepMessage, Title: "page/not_connected", App: req.app.Name(), AppID: req.app.ID().String(), Error: problem, ContinueURL: p.onward(req),
	})
}

// onward is the authorization request without what asked to link.
func (p *Provider) onward(req *request) string {
	next := *req
	next.query = url.Values{}
	for key, values := range req.query {
		if key != "link" {
			next.query[key] = values
		}
	}
	return p.signedIn(&next)
}

// leave sends the browser to the provider, for a sign-in or, with linkTo, to
// connect it to that user.
func (p *Provider) leave(w http.ResponseWriter, r *http.Request, req *request, providerID string, linkTo uuid.UUID) {
	location, token, err := p.Federation.Begin(r.Context(), federation.Start{
		App: req.app, Provider: providerID, Query: req.query.Encode(), LinkTo: linkTo, InWeChat: inWeChat(r),
		// A request that wants the user to sign in wants that of the provider,
		// as does connecting an account of theirs there.
		Fresh: linkTo != (uuid.UUID{}) || slices.Contains(req.prompt, "login") || req.maxAge >= 0 || req.query.Has("link"),
	})
	if err != nil {
		p.providerFailed(r, providerID, err)
		if linkTo != (uuid.UUID{}) {
			p.unlinked(w, r, req, p.linkProblem(r, err))
			return
		}
		p.renderError(w, r, p.newView(r, req), err)
		return
	}
	http.SetCookie(w, p.named(flowCookie(token), token, int(identity.RedirectLifetime.Seconds())))
	seeOther(w, location)
}

// providerFailed records why a sign-in with a provider did not work, which the
// page does not say: a wrong secret, say, that only the operator can put
// right.
func (p *Provider) providerFailed(r *http.Request, providerID string, err error) {
	p.Logger.WarnContext(r.Context(), "sign-in with a provider failed", "provider", providerID, "error", err)
}

// askToConnect asks the signed-on user whether to connect the provider that
// the authorization request's link names, which the app sends them to from
// its account settings.
func (p *Provider) askToConnect(w http.ResponseWriter, r *http.Request, req *request, userID uuid.UUID) {
	provider, _ := req.app.Provider(req.query.Get("link"))
	p.ask(w, r, req, userID, view{Provider: choice{ID: provider.ID, Name: provider.Name}, ContinueURL: p.onward(req)})
}

// recent reports a sign-on new enough to add a way to sign in from, so that a
// browser left open does not give its account away.
func (p *Provider) recent(signOn *session.Session) bool {
	return p.Clock.Now().Sub(signOn.AuthenticatedAt()) <= accounts.RecentSignIn
}

// connect takes the yes to askToConnect. An account that signed in since the
// question is asked anew.
func (p *Provider) connect(w http.ResponseWriter, r *http.Request, req *request, providerID, userID string) {
	signOn, ok := p.confirming(w, r, req)
	if !ok {
		return
	}
	if signOn.UserID().String() != userID {
		seeOther(w, p.issuer+authorizePath+"?"+req.query.Encode())
		return
	}
	p.leave(w, r, req, providerID, signOn.UserID())
}

// decline forgets the identity that waits.
func (p *Provider) decline(w http.ResponseWriter, r *http.Request, req *request) {
	if f, token := p.held(r, req.app); f != nil {
		if _, err := p.Federation.Release(r.Context(), token); err != nil && !errors.Is(err, identity.ErrNoFlow) {
			p.failPage(w, r, err)
			return
		}
	}
	http.SetCookie(w, p.named(linkCookie(req.app), "", -1))
	seeOther(w, p.issuer+loginPath+"?"+req.query.Encode())
}

// postedBack takes the answer of a provider that posts it, as Apple does.
// Another site's post carries no Lax cookie; the same as a navigation does.
func (p *Provider) postedBack(w http.ResponseWriter, r *http.Request) {
	if err := parseForm(w, r); err != nil {
		p.errorPage(w, r, http.StatusBadRequest, "page/invalid_request")
		return
	}
	answer := url.Values{}
	for _, name := range []string{"state", "code", "error", "user"} {
		if value := r.PostForm.Get(name); value != "" {
			answer.Set(name, value)
		}
	}
	seeOther(w, p.issuer+callbackPath+"?"+answer.Encode())
}

// callback takes the browser back from a provider.
func (p *Provider) callback(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	token := q.Get("state")
	started := p.named(flowCookie(token), "", -1)
	if c, err := r.Cookie(started.Name); err != nil || token == "" || c.Value != token {
		p.errorPage(w, r, http.StatusBadRequest, "page/flow_expired")
		return
	}
	http.SetCookie(w, started)
	f, err := p.Federation.Return(r.Context(), token)
	if errors.Is(err, identity.ErrNoFlow) {
		p.errorPage(w, r, http.StatusBadRequest, "page/flow_expired")
		return
	}
	if err != nil {
		p.failPage(w, r, err)
		return
	}
	req, err := p.resume(r.Context(), f)
	if err != nil {
		p.failPage(w, r, err)
		return
	}
	if req == nil {
		p.errorPage(w, r, http.StatusBadRequest, "page/invalid_request")
		return
	}
	r = p.withLook(r, req.query)
	if q.Get("error") != "" || q.Get("code") == "" {
		// The user turned back, or the provider would not have them.
		if said := q.Get("error"); said != "" && said != "access_denied" && said != "user_cancelled_authorize" {
			p.providerFailed(r, f.Provider, fmt.Errorf("the provider answered %q", said))
		}
		if f.LinkTo != (uuid.UUID{}) {
			seeOther(w, p.onward(req))
			return
		}
		p.reject(w, r, p.newView(r, req), "page/provider_cancelled")
		return
	}
	who, err := p.Federation.Identify(r.Context(), f, token, federation.Answer{Code: q.Get("code"), User: q.Get("user")})
	if err != nil {
		p.providerFailed(r, f.Provider, err)
	}
	switch {
	case err != nil && f.LinkTo != (uuid.UUID{}):
		p.unlinked(w, r, req, p.linkProblem(r, err))
	case err != nil:
		p.renderError(w, r, p.newView(r, req), err)
	case f.LinkTo != (uuid.UUID{}):
		p.connected(w, r, req, f.LinkTo, who)
	default:
		p.signInAs(w, r, req, f, who)
	}
}

// resume is the authorization request that the flow left from, or nil if it
// is no longer one to answer.
func (p *Provider) resume(ctx context.Context, f *identity.Flow) (*request, error) {
	query, err := url.ParseQuery(f.Query)
	if err != nil {
		return nil, err
	}
	req, refused, err := p.parse(ctx, query)
	if refused != nil || req != nil && req.app.ID() != f.AppID {
		return nil, err
	}
	return req, err
}

// signInAs signs in whom the provider named, or keeps them until the owner of
// an account signs in to take them.
func (p *Provider) signInAs(w http.ResponseWriter, r *http.Request, req *request, f *identity.Flow, who identity.External) {
	// A sign-in in order to connect another provider makes no account.
	connecting := req.query.Has("link")
	tokens, err := p.SignIns.SignInWithIdentity(sessions.ForSignOn(r.Context()), sessions.IdentityCredentials{
		AppID: req.app.ID(), Identity: who, ExistingOnly: connecting,
	})
	if errors.Is(err, sessions.ErrNotLinked) && connecting {
		provider, _ := req.app.Provider(f.Provider)
		p.turnAway(w, r, p.newView(r, req), "page/no_account_here", "name", provider.Name)
		return
	}
	if errors.Is(err, sessions.ErrNotLinked) || errors.Is(err, admission.ErrRequired) {
		token, err := p.Federation.Hold(r.Context(), f, who)
		if err != nil {
			p.failPage(w, r, err)
			return
		}
		http.SetCookie(w, p.named(linkCookie(req.app), token, int(identity.LinkLifetime.Seconds())))
		// A navigation, so that the page sees the cookie.
		seeOther(w, p.issuer+loginPath+"?"+req.query.Encode())
		return
	}
	v := p.newView(r, req)
	if errors.Is(err, session.ErrInvalidCredentials) {
		p.reject(w, r, v, "page/account_disabled")
		return
	}
	p.finish(w, r, req, v, tokens, err)
}

// connected links the provider to the user who asked, if they are still the
// one signed on.
func (p *Provider) connected(w http.ResponseWriter, r *http.Request, req *request, userID uuid.UUID, who identity.External) {
	signOn, err := p.SignIns.SignOn(r.Context(), req.app, p.signOnToken(r, req.app))
	if errors.Is(err, session.ErrInvalidToken) || err == nil && signOn.UserID() != userID {
		p.errorPage(w, r, http.StatusBadRequest, "page/flow_expired")
		return
	}
	if err != nil {
		p.failPage(w, r, err)
		return
	}
	err = p.Accounts.LinkIdentity(r.Context(), req.app.ID(), userID, who)
	switch {
	case errors.Is(err, identity.ErrTaken) || errors.Is(err, identity.ErrTooMany) ||
		errors.Is(err, user.ErrEmailUnverified) || errors.Is(err, user.ErrPhoneUnverified):
		p.unlinked(w, r, req, p.linkProblem(r, err))
	case err != nil:
		p.failPage(w, r, err)
	default:
		seeOther(w, p.onward(req))
	}
}
