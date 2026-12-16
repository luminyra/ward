package oidc

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/luminyra/ward/internal/port/rpc"
)

// ServiceTokens issues the platform's services tokens of their own, by the
// client credentials grant. The errors of Issue say their OAuth code:
// invalid_client, invalid_target or invalid_scope.
type ServiceTokens interface {
	// Supported reports whether any service may ask.
	Supported() bool
	Issue(ctx context.Context, id, secret, audience, scope string) (string, time.Duration, []string, error)
}

var serviceErrors = map[string]int{"invalid_client": http.StatusUnauthorized, "invalid_target": http.StatusBadRequest, "invalid_scope": http.StatusBadRequest}

// serviceToken answers the client credentials grant of a service, which
// authenticates with its name and secret, in Basic or in the form, and asks
// for the service it will call as audience.
func (p *Provider) serviceToken(w http.ResponseWriter, r *http.Request) {
	form := r.PostForm
	if !single(form) {
		writeOAuthError(w, http.StatusBadRequest, "invalid_request", "The body must be a form without repeated parameters.")
		return
	}
	if r.Header.Get("Origin") != "" {
		writeOAuthError(w, http.StatusBadRequest, "invalid_request", "A service secret must not be used in a browser.")
		return
	}
	id, secret := form.Get("client_id"), form.Get("client_secret")
	if basicID, basicSecret, ok := r.BasicAuth(); ok {
		decodedID, idErr := url.QueryUnescape(basicID)
		decodedSecret, secretErr := url.QueryUnescape(basicSecret)
		if idErr != nil || secretErr != nil || secret != "" || id != "" && id != decodedID {
			writeOAuthError(w, http.StatusBadRequest, "invalid_request", "Authenticate the client once.")
			return
		}
		id, secret = decodedID, decodedSecret
	}
	if !rpc.Allowed(r.Context(), p.Clients) {
		tooMany(w)
		return
	}
	token, ttl, scopes, err := p.Services.Issue(r.Context(), id, secret, form.Get("audience"), form.Get("scope"))
	if err != nil {
		status, known := serviceErrors[err.Error()]
		if !known {
			p.fail(w, r, err)
			return
		}
		if status == http.StatusUnauthorized {
			w.Header().Set("WWW-Authenticate", `Basic realm="ward"`)
		}
		writeOAuthError(w, status, err.Error(), "The service, its secret, audience or scope is not one ward knows.")
		return
	}
	body := map[string]any{"access_token": token, "token_type": "Bearer", "expires_in": int(ttl.Seconds())}
	if len(scopes) > 0 {
		body["scope"] = strings.Join(scopes, " ")
	}
	writeJSON(w, http.StatusOK, body)
}
