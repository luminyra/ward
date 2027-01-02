package oidc

import (
	"errors"
	"net/http"
	"net/url"
	"strings"
	"uuid"

	"github.com/luminyra/trans"
	"github.com/luminyra/ward/internal/application/sessions"
	"github.com/luminyra/ward/internal/domain/activity"
	"github.com/luminyra/ward/internal/domain/app"
	"github.com/luminyra/ward/internal/domain/oauth"
	"github.com/luminyra/ward/internal/domain/session"
	"github.com/luminyra/ward/internal/port/rpc"
)

// client is the app that a call to the token or revocation endpoint is of.
type client struct {
	// app is nil for a registered client, which is no app's.
	app        *app.App
	registered *oauth.Client
	// authenticated says that the app gave a secret key of its own.
	authenticated bool
}

// caller reads a back-channel request and the app that makes it: by its ID
// alone when it can keep no secret, or with one of its secret keys, which a
// browser may not send. It answers and returns false when it refuses.
//
// Cached credentials require no database lookup. Only calls without a
// valid secret count against the end-user limit. A backend's address and
// User-Agent do not describe the user, so the returned request omits them.
func (p *Provider) caller(w http.ResponseWriter, r *http.Request) (*http.Request, client, bool) {
	refuse := func(status int, code, description string) (*http.Request, client, bool) {
		writeOAuthError(w, status, code, description)
		return nil, client{}, false
	}
	if err := parseForm(w, r); err != nil || !single(r.PostForm) {
		return refuse(http.StatusBadRequest, "invalid_request", "The body must be a form without repeated parameters.")
	}
	id, secret := r.PostForm.Get("client_id"), r.PostForm.Get("client_secret")
	basicID, basicSecret, basic := r.BasicAuth()
	if basic {
		// RFC 6749 section 2.3.1 form-encodes both before base64.
		decodedID, idErr := url.QueryUnescape(basicID)
		decodedSecret, secretErr := url.QueryUnescape(basicSecret)
		if idErr != nil || secretErr != nil || secret != "" || id != "" && id != decodedID {
			return refuse(http.StatusBadRequest, "invalid_request", "Authenticate the client once.")
		}
		id, secret = decodedID, decodedSecret
	}
	if secret != "" && r.Header.Get("Origin") != "" {
		return refuse(http.StatusBadRequest, "invalid_request", "A secret key must not be used in a browser.")
	}
	if p.isRegistered(id) {
		return p.registeredCaller(w, r, id, secret)
	}
	if secret != "" {
		if owner, ok := p.Apps.CachedSecretKey(secret); ok {
			if parsed, err := uuid.Parse(id); err == nil && parsed == owner.ID() {
				return r.WithContext(activity.WithClient(r.Context(), activity.Client{})), client{app: owner, authenticated: true}, true
			}
		}
	}
	if rpc.CheckLookup(p.Clients, rpc.ClientIP(r.Context())) != nil {
		tooMany(w)
		return nil, client{}, false
	}
	a, err := p.client(r.Context(), id)
	if err != nil {
		p.fail(w, r, err)
		return nil, client{}, false
	}
	if a != nil && !p.allowOrigin(w, r, a.ID()) {
		return nil, client{}, false
	}
	authenticated := false
	if a != nil && secret != "" {
		owner, err := p.Apps.BySecretKey(r.Context(), secret)
		if err != nil && !isNotFound(err) {
			p.fail(w, r, err)
			return nil, client{}, false
		}
		authenticated = err == nil && owner.ID() == a.ID()
	}
	if !authenticated && !rpc.Allowed(r.Context(), p.Clients) {
		tooMany(w)
		return nil, client{}, false
	}
	if a == nil || secret != "" && !authenticated {
		if basic {
			w.Header().Set("WWW-Authenticate", `Basic realm="ward"`)
		}
		return refuse(http.StatusUnauthorized, "invalid_client", "Unknown client or wrong secret.")
	}
	if authenticated {
		r = r.WithContext(activity.WithClient(r.Context(), activity.Client{}))
	}
	return r, client{app: a, authenticated: authenticated}, true
}

// token trades a code or a refresh token for tokens.
func (p *Provider) token(w http.ResponseWriter, r *http.Request) {
	if p.services() || p.Machines != nil {
		if err := parseForm(w, r); err != nil {
			writeOAuthError(w, http.StatusBadRequest, "invalid_request", "The body must be a form without repeated parameters.")
			return
		}
		switch {
		case p.Machines != nil && isMachineGrant(r):
			p.machineToken(w, r)
			return
		case p.services() && r.PostForm.Get("grant_type") == "client_credentials":
			p.serviceToken(w, r)
			return
		}
	}
	r, from, ok := p.caller(w, r)
	if !ok {
		return
	}
	form := r.PostForm
	var (
		granted sessions.Granted
		err     error
	)
	switch grant := form.Get("grant_type"); {
	case grant != "authorization_code" && grant != "refresh_token":
		writeOAuthError(w, http.StatusBadRequest, "unsupported_grant_type", "grant_type must be authorization_code or refresh_token.")
		return
	case from.registered != nil:
		granted, err = p.trade(r.Context(), from.registered, form) //nolint:contextcheck // caller's request derives from r's.
	case grant == "authorization_code":
		granted, err = p.SignIns.Exchange(r.Context(), sessions.CodeExchange{ //nolint:contextcheck // caller's request derives from r's.
			AppID: from.app.ID(), Code: form.Get("code"), RedirectURI: form.Get("redirect_uri"), Verifier: form.Get("code_verifier"),
			Authenticated: from.authenticated,
		})
	default:
		options, ok := organization(form)
		if !ok {
			writeOAuthError(w, http.StatusBadRequest, "invalid_request", "organization must be the ID of one, or empty.")
			return
		}
		if from.authenticated {
			options = append(options, sessions.Authenticated())
		}
		granted.Tokens, err = p.SignIns.Refresh(r.Context(), from.app.ID(), form.Get("refresh_token"), options...) //nolint:contextcheck // caller's request derives from r's.
	}
	if err != nil {
		p.tokenError(w, r, err)
		return
	}
	body := map[string]any{
		"access_token":  granted.AccessToken,
		"token_type":    "Bearer",
		"expires_in":    int(granted.AccessTokenExpiresAt.Sub(p.Clock.Now()).Seconds()),
		"refresh_token": granted.RefreshToken,
	}
	if granted.IDToken != "" {
		body["id_token"] = granted.IDToken
	}
	if len(granted.Scopes) > 0 {
		body["scope"] = strings.Join(granted.Scopes, " ")
	}
	writeJSON(w, http.StatusOK, body)
}

// organization reads the parameter of a refresh that switches the session's
// organization, or leaves it when empty.
func organization(form url.Values) ([]sessions.RefreshOption, bool) {
	if !form.Has("organization") {
		return nil, true
	}
	var id uuid.UUID
	if value := form.Get("organization"); value != "" {
		parsed, err := uuid.Parse(value)
		if err != nil {
			return nil, false
		}
		id = parsed
	}
	return []sessions.RefreshOption{sessions.InOrganization(id)}, true
}

func (p *Provider) tokenError(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, oauth.ErrInvalidGrant):
		writeOAuthError(w, http.StatusBadRequest, "invalid_grant", "The code, redirect_uri or code_verifier does not fit, or has expired.")
	case errors.Is(err, oauth.ErrInvalidTarget):
		writeOAuthError(w, http.StatusBadRequest, "invalid_target", "resource is not the one that was granted.")
	case errors.Is(err, session.ErrClientRequired):
		writeOAuthError(w, http.StatusUnauthorized, "invalid_client", "Authenticate with the secret key that the session was got with.")
	case errors.Is(err, session.ErrInvalidToken):
		writeOAuthError(w, http.StatusBadRequest, "invalid_grant", "Invalid or expired refresh token.")
	default:
		problem := trans.Public(rpc.Public(err))
		if problem.Status >= http.StatusInternalServerError {
			p.fail(w, r, err)
			return
		}
		writeOAuthError(w, problem.Status, "invalid_request", problem.Message)
	}
}

// revoke signs out the session of a refresh token of the app or client. Any other token
// is revoked already, as far as the app is concerned.
func (p *Provider) revoke(w http.ResponseWriter, r *http.Request) {
	r, from, ok := p.caller(w, r)
	if !ok {
		return
	}
	var err error
	if token := r.PostForm.Get("token"); from.registered != nil {
		err = p.SignIns.LogoutClient(r.Context(), from.registered.ID, token) //nolint:contextcheck // caller's request derives from r's.
	} else {
		err = p.SignIns.Logout(r.Context(), from.app.ID(), token) //nolint:contextcheck // as above
	}
	if err != nil {
		p.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusOK)
}

// userInfo says who an access token is of: what ward's account API tells the
// same token, whatever scopes were asked for.
func (p *Provider) userInfo(w http.ResponseWriter, r *http.Request) {
	u, appID, err := p.SignIns.UserOf(r.Context(), bearer(r), rpc.AccessCheck(p.Clients, rpc.ClientIP(r.Context())))
	if rpc.IsRateLimited(err) {
		tooMany(w)
		return
	}
	if errors.Is(err, session.ErrInvalidAccessToken) {
		if !p.allowOrigin(w, r, uuid.UUID{}) {
			return
		}
		w.Header().Set("WWW-Authenticate", `Bearer error="invalid_token"`)
		writeOAuthError(w, http.StatusUnauthorized, "invalid_token", "Invalid or expired access token.")
		return
	}
	if err != nil {
		p.fail(w, r, err)
		return
	}
	// Now that the app is known, its origins alone may read the answer.
	w.Header().Del("Access-Control-Allow-Origin")
	if !p.allowOrigin(w, r, appID) {
		return
	}
	if !rpc.AllowedUser(p.Clients, u.ID()) {
		tooMany(w)
		return
	}
	claims := map[string]any{"sub": u.ID().String()}
	if email := u.Email().String(); email != "" {
		claims["email"], claims["email_verified"] = email, u.EmailVerified()
	}
	if phone := u.Phone(); phone != "" {
		claims["phone_number"], claims["phone_number_verified"] = phone, u.PhoneVerified()
	}
	if username := u.Username(); username != "" {
		claims["preferred_username"] = username
	}
	if name := u.DisplayName(); name != "" {
		claims["name"] = name
	}
	if u.Picture() != "" {
		a, err := p.Apps.App(r.Context(), appID)
		if err != nil {
			p.fail(w, r, err)
			return
		}
		if picture := a.URLOf(u.Picture()); picture != "" {
			claims["picture"] = picture
		}
	}
	writeJSON(w, http.StatusOK, claims)
}
