package oidc

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"time"
	"uuid"

	"github.com/luminyra/ward/internal/domain/app"
	"github.com/luminyra/ward/internal/domain/session"
)

// signOutRequest is an app's request to sign its user out of ward.
type signOutRequest struct {
	app *app.App
	// who is whom the app's ID token names, and zero without one.
	who   session.Identity
	query url.Values
}

// parseSignOut reads a sign-out request. It returns nil for one that names no
// app, by client_id or an ID token it was issued.
func (p *Provider) parseSignOut(ctx context.Context, q url.Values) (*signOutRequest, error) {
	req := &signOutRequest{query: q}
	clientID := q.Get("client_id")
	if hint := q.Get("id_token_hint"); hint != "" {
		// A matching hint suppresses confirmation. Allow only a short
		// grace for clock skew, independent of a long session lifetime.
		who, err := p.Hints.Hint(ctx, hint, min(p.Lifetime, 5*time.Minute))
		if errors.Is(err, session.ErrInvalidAccessToken) || err == nil && clientID != "" && clientID != who.AppID.String() {
			return nil, nil //nolint:nilnil // not a request ward can answer
		}
		if err != nil {
			return nil, err
		}
		clientID, req.who = who.AppID.String(), who
	}
	a, err := p.client(ctx, clientID)
	if err != nil || a == nil || !single(q) {
		return nil, err
	}
	req.app = a
	return req, nil
}

// logout ends the browser's sign-on to the app's pool, with the sessions
// started from it, and those of the sign-on an ID token came from, which may
// have lapsed. An ID token of the signed-on user says that their app asks;
// without one, the user is asked first, or any site could sign them out.
func (p *Provider) logout(w http.ResponseWriter, r *http.Request) {
	query, confirmed := r.URL.Query(), false
	if r.Method == http.MethodPost {
		if err := parseForm(w, r); err != nil {
			p.errorPage(w, r, http.StatusBadRequest, "page/invalid_request")
			return
		}
		// An app's post carries no Lax cookie; the same request as a
		// navigation does.
		if r.PostForm.Get("action") != "logout" {
			seeOther(w, p.issuer+logoutPath+"?"+r.PostForm.Encode())
			return
		}
		if !p.sameOrigin(r) {
			p.errorPage(w, r, http.StatusForbidden, "page/invalid_request")
			return
		}
		confirmed = true
	}
	req, err := p.parseSignOut(r.Context(), query)
	if err != nil {
		p.failPage(w, r, err)
		return
	}
	if req == nil {
		p.errorPage(w, r, http.StatusBadRequest, "page/invalid_request")
		return
	}
	// The app may sign its own user out, wherever the browser stands now.
	if req.who.SessionID != (uuid.UUID{}) {
		if err := p.SignIns.SignOutOf(r.Context(), req.who.UserID, req.who.SessionID); err != nil {
			p.failPage(w, r, err)
			return
		}
	}
	token := p.signOnToken(r, req.app)
	signOn, err := p.SignIns.FindSignOn(r.Context(), req.app, token)
	switch {
	case errors.Is(err, session.ErrInvalidToken):
		// Signed out already.
	case err != nil:
		p.failPage(w, r, err)
		return
	case !confirmed && signOn.UserID() != req.who.UserID:
		p.render(w, r, http.StatusOK, view{Step: stepLogout, Title: "page/sign_out", App: req.app.Name(), Action: p.issuer + logoutPath + "?" + query.Encode()})
		return
	default:
		if err := p.SignIns.SignOut(r.Context(), req.app, token); err != nil {
			p.failPage(w, r, err)
			return
		}
	}
	p.forget(w, req.app)
	p.signedOut(w, r, req)
}

// signedOut sends the browser where the app asked, if it may.
func (p *Provider) signedOut(w http.ResponseWriter, r *http.Request, req *signOutRequest) {
	uri := req.query.Get("post_logout_redirect_uri")
	if !req.app.AllowsPostLogout(uri) {
		p.render(w, r, http.StatusOK, view{Step: stepMessage, Message: p.Messages.For(r.Header.Get("Accept-Language")).T("page/signed_out")})
		return
	}
	if state := req.query.Get("state"); state != "" {
		to, err := url.Parse(uri)
		if err != nil {
			p.failPage(w, r, err)
			return
		}
		q := to.Query()
		q.Set("state", state)
		to.RawQuery = q.Encode()
		uri = to.String()
	}
	seeOther(w, uri)
}
