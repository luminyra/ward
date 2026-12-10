// Package oauth serves the OAuth client credentials grant and public metadata.
package oauth

import (
	"context"
	"errors"
	"log/slog"
	"mime"
	"net/http"
	"net/url"
	"strings"

	"github.com/luminyra/resil"
	"github.com/luminyra/trans"
	"github.com/luminyra/ward/internal/auth"
)

var supportedScopes = []string{
	"ward.me", "ward.tenants.read", "ward.tenants.write", "ward.users.read", "ward.users.write",
	"ward.roles.read", "ward.roles.write", "ward.service_accounts.read", "ward.service_accounts.write", "ward.audit.read",
}

type TokenIssuer func(context.Context, string, string, []string) (auth.ClientToken, error)

// Mount registers the standard OAuth endpoints on Ward's HTTP mux.
func Mount(mux *http.ServeMux, issuer string, limiter *resil.Limiter, grant TokenIssuer, jwks http.Handler, logger *slog.Logger) {
	mux.Handle("POST /oauth2/token", trans.Chain(tokenEndpoint(limiter, grant), trans.Recover(logger)))
	mux.Handle("GET /.well-known/jwks.json", trans.Chain(jwks, trans.Recover(logger)))
	mux.Handle("GET /.well-known/oauth-authorization-server", trans.Chain(metadataEndpoint(issuer), trans.Recover(logger)))
}

func metadataEndpoint(issuer string) http.HandlerFunc {
	base := strings.TrimRight(issuer, "/")
	return func(w http.ResponseWriter, r *http.Request) {
		_ = trans.WriteJSON(w, http.StatusOK, struct {
			Issuer               string   `json:"issuer"`
			TokenEndpoint        string   `json:"token_endpoint"`
			JWKSURI              string   `json:"jwks_uri"`
			GrantTypes           []string `json:"grant_types_supported"`
			TokenEndpointMethods []string `json:"token_endpoint_auth_methods_supported"`
			Scopes               []string `json:"scopes_supported"`
		}{
			Issuer: issuer, TokenEndpoint: base + "/oauth2/token", JWKSURI: base + "/.well-known/jwks.json",
			GrantTypes: []string{"client_credentials"}, TokenEndpointMethods: []string{"client_secret_basic"}, Scopes: supportedScopes,
		})
	}
}

type responseError struct {
	Code        string `json:"error"`
	Description string `json:"error_description"`
}

func invalidRequest(w http.ResponseWriter) {
	_ = trans.WriteJSON(w, http.StatusBadRequest, responseError{"invalid_request", "Submit a valid token request."})
}

func invalidClient(w http.ResponseWriter) {
	w.Header().Set("WWW-Authenticate", "Basic")
	_ = trans.WriteJSON(w, http.StatusUnauthorized, responseError{"invalid_client", "Client authentication failed."})
}

func tokenEndpoint(limiter *resil.Limiter, grant TokenIssuer) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Pragma", "no-cache")
		if !limiter.Allow() {
			_ = trans.WriteJSON(w, http.StatusTooManyRequests, responseError{"temporarily_unavailable", "Too many requests."})
			return
		}
		media, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
		if err != nil || media != "application/x-www-form-urlencoded" || r.ParseForm() != nil {
			invalidRequest(w)
			return
		}
		form := r.PostForm
		if len(form["grant_type"]) != 1 || form.Get("grant_type") == "" || len(form["scope"]) > 1 || form.Has("client_id") || form.Has("client_secret") {
			invalidRequest(w)
			return
		}
		if form.Get("grant_type") != "client_credentials" {
			_ = trans.WriteJSON(w, http.StatusBadRequest, responseError{"unsupported_grant_type", "This grant type is not supported."})
			return
		}
		clientID, clientSecret, ok := r.BasicAuth()
		if !ok {
			invalidClient(w)
			return
		}
		clientID, idErr := url.QueryUnescape(clientID)
		clientSecret, secretErr := url.QueryUnescape(clientSecret)
		if idErr != nil || secretErr != nil || clientID == "" || clientSecret == "" {
			invalidClient(w)
			return
		}
		var requested []string
		if scope := form.Get("scope"); scope != "" {
			requested = strings.Split(scope, " ")
		}
		token, err := grant(r.Context(), clientID, clientSecret, requested)
		switch {
		case errors.Is(err, auth.ErrInvalidClient):
			invalidClient(w)
		case errors.Is(err, auth.ErrInvalidScope):
			_ = trans.WriteJSON(w, http.StatusBadRequest, responseError{"invalid_scope", "Requested scopes are not granted to this client."})
		case err != nil:
			_ = trans.WriteJSON(w, http.StatusInternalServerError, responseError{"server_error", "Token issuance failed."})
		default:
			_ = trans.WriteJSON(w, http.StatusOK, token)
		}
	}
}
