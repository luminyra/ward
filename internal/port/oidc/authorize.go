package oidc

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
	"uuid"

	"github.com/luminyra/ward/internal/application/sessions"
	"github.com/luminyra/ward/internal/domain/app"
	"github.com/luminyra/ward/internal/domain/oauth"
	"github.com/luminyra/ward/internal/domain/session"
)

// maxParameter bounds the state and nonce, which ward keeps or carries.
const maxParameter = 2048

// request is an authorization request that may be answered at its redirect
// URI.
type request struct {
	app *app.App
	// client is the registered client that asks for the resource of the app, or
	// nil when the app itself does.
	client      *oauth.Client
	resource    string
	query       url.Values
	redirectURI string
	state       string
	nonce       string
	challenge   string
	scopes      []string
	prompt      []string
	// maxAge is how long ago the user may have signed on, or negative for
	// any time.
	maxAge time.Duration
	// subject is the user the app expects, or zero for any.
	subject uuid.UUID
}

// refusal is why an authorization request is not granted, as RFC 6749 section
// 4.1.2.1 names it.
type refusal struct{ code, description string }

// parse reads an authorization request. It returns nil for one that names no
// app with that redirect URI, which must not be sent anywhere; any other
// fault comes as a refusal to send back to the app. The app is a registered
// client's by the resource it asks for; see parseRegistered.
func (p *Provider) parse(ctx context.Context, q url.Values) (*request, *refusal, error) {
	if p.isRegistered(q.Get("client_id")) {
		return p.parseRegistered(ctx, q)
	}
	a, err := p.client(ctx, q.Get("client_id"))
	if err != nil || a == nil {
		return nil, nil, err
	}
	r := newRequest(a, q)
	if !single(q) || !a.AllowsRedirect(r.redirectURI) {
		return nil, nil, nil
	}
	return p.check(ctx, r)
}

// newRequest reads the parameters, which are yet to be checked.
func newRequest(a *app.App, q url.Values) *request {
	return &request{
		app: a, query: q, redirectURI: q.Get("redirect_uri"), state: q.Get("state"), nonce: q.Get("nonce"),
		challenge: q.Get("code_challenge"), scopes: oauth.ParseScopes(q.Get("scope")), prompt: strings.Fields(q.Get("prompt")),
		maxAge: -1,
	}
}

// check reports what is wrong with a request that may be answered at its
// redirect URI, as a refusal to send there. A registered client's has no app
// without a resource that names one.
func (p *Provider) check(ctx context.Context, r *request) (*request, *refusal, error) {
	q, a := r.query, r.app
	if !plain(r.state) || !plain(r.nonce) {
		r.state = ""
		return r, &refusal{"invalid_request", "state and nonce may have 2048 printable characters."}, nil
	}
	switch {
	case a == nil:
		return r, &refusal{"invalid_target", "resource must name a server that this one signs in to."}, nil
	case q.Has("request"):
		return r, &refusal{"request_not_supported", "Request objects are not supported."}, nil
	case q.Has("request_uri"):
		return r, &refusal{"request_uri_not_supported", "Request objects are not supported."}, nil
	case q.Get("response_type") != "code":
		return r, &refusal{"unsupported_response_type", "response_type must be code."}, nil
	case q.Has("response_mode") && q.Get("response_mode") != "query":
		return r, &refusal{"invalid_request", "response_mode must be query."}, nil
	case q.Get("code_challenge_method") != "S256" || !oauth.ValidChallenge(r.challenge):
		return r, &refusal{"invalid_request", "PKCE with an S256 code_challenge is required."}, nil
	case len(r.prompt) > 1 && slices.Contains(r.prompt, "none"):
		return r, &refusal{"invalid_request", "prompt=none must be alone."}, nil
	}
	if q.Has("link") {
		if _, ok := a.Provider(q.Get("link")); !ok || slices.Contains(r.prompt, "none") {
			return r, &refusal{"invalid_request", "link must name an identity provider of the app, without prompt=none."}, nil
		}
	}
	if q.Has("max_age") {
		seconds, err := strconv.ParseUint(q.Get("max_age"), 10, 31)
		if err != nil {
			return r, &refusal{"invalid_request", "max_age must be a number of seconds."}, nil //nolint:nilerr // the app's fault, not ward's
		}
		r.maxAge = time.Duration(seconds) * time.Second
	}
	if hint := q.Get("id_token_hint"); hint != "" {
		who, err := p.Hints.Hint(ctx, hint, max(p.Lifetime, a.SessionTimes().Lifetime))
		if errors.Is(err, session.ErrInvalidAccessToken) || err == nil && who.AppID != a.ID() {
			return r, &refusal{"invalid_request", "id_token_hint is not an ID token of this app's."}, nil
		}
		if err != nil {
			return nil, nil, err
		}
		r.subject = who.UserID
	}
	return r, nil, nil
}

// without returns the request without the parameter key, so that the login
// page, and the request it resumes, do not act on it again.
func (r *request) without(key string) *request {
	if !r.query.Has(key) {
		return r
	}
	next := *r
	next.query = r.query.Clone()
	next.query.Del(key)
	return &next
}

// expects reports whether the request may connect a provider to the user: one
// with a hint connects to that account alone.
func (r *request) expects(userID uuid.UUID) bool {
	return !r.query.Has("link") || r.subject == (uuid.UUID{}) || r.subject == userID
}

// plain reports whether s is short enough, and text that can be stored.
func plain(s string) bool {
	return len(s) <= maxParameter && utf8.ValidString(s) && !strings.ContainsFunc(s, unicode.IsControl)
}

// reply sends the browser back to the app with the parameters.
func (p *Provider) reply(w http.ResponseWriter, r *http.Request, req *request, params url.Values) {
	answerLook(r, req.query, params)
	if req.state != "" {
		params.Set("state", req.state)
	}
	params.Set("iss", p.Issuer)
	separator := "?"
	if strings.Contains(req.redirectURI, "?") {
		separator = "&"
	}
	w.Header().Set("Location", req.redirectURI+separator+params.Encode())
	w.WriteHeader(http.StatusSeeOther)
}

func (p *Provider) refuse(w http.ResponseWriter, r *http.Request, req *request, why refusal) {
	p.reply(w, r, req, url.Values{"error": {why.code}, "error_description": {why.description}})
}

// seeOther redirects to a URL of ward's, which may carry the request on.
func seeOther(w http.ResponseWriter, location string) {
	w.Header().Set("Location", location)
	w.WriteHeader(http.StatusSeeOther)
}

// authorize grants a signed-on browser's app a code, and sends any other
// browser to the login page first. For a registered client it asks the user.
func (p *Provider) authorize(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodPost {
		// Another site's post carries no Lax cookie; the same request as a
		// navigation does.
		if err := parseForm(w, r); err != nil {
			p.errorPage(w, r, http.StatusBadRequest, "page/invalid_request")
			return
		}
		seeOther(w, p.issuer+authorizePath+"?"+r.PostForm.Encode())
		return
	}
	req, refused, err := p.parse(r.Context(), r.URL.Query())
	switch {
	case err != nil:
		p.failPage(w, r, err)
		return
	case req == nil:
		p.unanswerable(w, r)
		return
	case refused != nil:
		p.refuse(w, r, req, *refused)
		return
	}
	token := p.signOnToken(r, req.app)
	signOn, err := p.SignIns.SignOn(r.Context(), req.app, token)
	if err != nil && !errors.Is(err, session.ErrInvalidToken) {
		p.failPage(w, r, err)
		return
	}
	switch {
	case p.asksSignIn(req, signOn):
		if slices.Contains(req.prompt, "none") {
			p.refuse(w, r, req, refusal{"login_required", "The user is not signed in."})
			return
		}
		// An app with sign-in screens of its own names the provider that the
		// user chose there, and skips ward's page on the way to it.
		hint := req.query.Get("provider")
		req = req.without("provider")
		if hint != "" && !req.query.Has("link") && p.offers(r, req.app, hint) {
			p.leave(w, r, req, hint, uuid.UUID{})
			return
		}
		seeOther(w, p.issuer+loginPath+"?"+req.query.Encode())
	case req.client != nil && slices.Contains(req.prompt, "none"):
		p.refuse(w, r, req, refusal{"consent_required", "The user is asked every time."})
	case req.client != nil:
		p.askConsent(w, r, req, signOn.UserID())
	case req.query.Has("link"):
		p.askToConnect(w, r, req, signOn.UserID())
	default:
		code, err := p.SignIns.Authorize(r.Context(), signOn, sessions.Authorization{
			AppID: req.app.ID(), RedirectURI: req.redirectURI, Challenge: req.challenge, Nonce: req.nonce, Scopes: req.scopes,
		})
		if err != nil {
			p.failPage(w, r, err)
			return
		}
		p.reply(w, r, req, url.Values{"code": {code}})
	}
}

// signedIn returns the authorization request to make again once the browser
// has signed on, which has then done what prompt, max_age and a hint of
// another user ask. A hint stays with link, which connects to that account
// alone.
func (p *Provider) signedIn(req *request) string {
	q := req.query.Clone()
	q.Del("prompt")
	q.Del("max_age")
	if !q.Has("link") {
		q.Del("id_token_hint")
	}
	return p.issuer + authorizePath + "?" + q.Encode()
}
