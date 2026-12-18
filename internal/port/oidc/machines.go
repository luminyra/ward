package oidc

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"github.com/luminyra/ward/internal/application/machines"
	"github.com/luminyra/ward/internal/domain/machine"
	"github.com/luminyra/ward/internal/port/rpc"
)

// AssertionType is the client_assertion_type of RFC 7523 with which a
// machine authenticates by a JWT it signed.
const AssertionType = "urn:ietf:params:oauth:client-assertion-type:jwt-bearer"

// MachineTokens trades machines' signed assertions for access tokens; see
// machines.Service.
type MachineTokens interface {
	Token(ctx context.Context, r machines.TokenRequest) (machines.Granted, error)
}

// isMachineGrant reports whether a token request is a machine's: the client
// credentials grant, authenticated by an assertion.
func isMachineGrant(r *http.Request) bool {
	return r.PostForm.Get("grant_type") == "client_credentials" && r.PostForm.Get("client_assertion_type") == AssertionType
}

// machineToken answers the client credentials grant of a machine, which
// authenticates with a JWT it signed (private_key_jwt), and gets an access
// token of its app. Requests count against the client's address until the
// assertion is verified, and against the machine after.
func (p *Provider) machineToken(w http.ResponseWriter, r *http.Request) {
	form := r.PostForm
	if !single(form) {
		writeOAuthError(w, http.StatusBadRequest, "invalid_request", "The body must be a form without repeated parameters.")
		return
	}
	if r.Header.Get("Origin") != "" {
		writeOAuthError(w, http.StatusBadRequest, "invalid_request", "A machine's key must not be used in a browser.")
		return
	}
	if _, _, basic := r.BasicAuth(); basic || form.Has("client_secret") {
		writeOAuthError(w, http.StatusBadRequest, "invalid_request", "Authenticate the client once.")
		return
	}
	granted, err := p.Machines.Token(r.Context(), machines.TokenRequest{
		Assertion: form.Get("client_assertion"), ClientID: form.Get("client_id"),
		Scopes: strings.Fields(form.Get("scope")), Audience: form.Get("audience"),
		Lookup: func() error { return rpc.CheckLookup(p.Clients, rpc.ClientIP(r.Context())) },
	})
	switch {
	case err == nil:
	case rpc.IsRateLimited(err):
		tooMany(w)
		return
	case errors.Is(err, machine.ErrInvalidAssertion), errors.Is(err, machine.ErrReplayed):
		// The log says why, which the client is not told.
		p.Logger.InfoContext(r.Context(), "machine assertion refused", "error", err)
		writeOAuthError(w, http.StatusUnauthorized, "invalid_client", "The assertion is not one that an enabled machine signed, once and lately, for ward.")
		return
	case errors.Is(err, machine.ErrInvalidScope):
		writeOAuthError(w, http.StatusBadRequest, "invalid_scope", "The machine does not have every scope asked for.")
		return
	case errors.Is(err, machines.ErrInvalidTarget):
		writeOAuthError(w, http.StatusBadRequest, "invalid_target", "A machine gets tokens of its own app alone.")
		return
	default:
		p.fail(w, r, err)
		return
	}
	body := map[string]any{"access_token": granted.AccessToken, "token_type": "Bearer", "expires_in": int(granted.ExpiresIn.Seconds())}
	if len(granted.Scopes) > 0 {
		body["scope"] = strings.Join(granted.Scopes, " ")
	}
	writeJSON(w, http.StatusOK, body)
}
