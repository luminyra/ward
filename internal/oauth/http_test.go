package oauth

import (
	"context"
	"encoding/json/v2"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/luminyra/resil"
	"github.com/luminyra/ward/internal/auth"
)

func testLimiter(t *testing.T, burst int) *resil.Limiter {
	t.Helper()
	limiter, err := resil.NewLimiter(resil.LimiterConfig{Rate: 1, Per: time.Hour, Burst: burst})
	if err != nil {
		t.Fatal("cannot configure token endpoint limiter")
	}
	return limiter
}

func TestTokenEndpoint(t *testing.T) {
	const goodForm = "grant_type=client_credentials"
	handler := tokenEndpoint(testLimiter(t, 30), func(_ context.Context, id, secret string, scopes []string) (auth.ClientToken, error) {
		if id == "client" && secret == "encoded+credential" && slices.Equal(scopes, []string{"orders.read", "orders.write"}) {
			return auth.ClientToken{AccessToken: "synthetic-access-token", TokenType: "Bearer", ExpiresIn: 900, Scope: strings.Join(scopes, " ")}, nil
		}
		switch id {
		case "scope":
			return auth.ClientToken{}, auth.ErrInvalidScope
		case "unavailable":
			return auth.ClientToken{}, errors.New("synthetic error")
		default:
			return auth.ClientToken{}, auth.ErrInvalidClient
		}
	})
	for _, tt := range []struct {
		name, form, media string
		user, credential  string
		wantError         string
		status            int
	}{
		{"success", goodForm + "&scope=orders.read+orders.write", "application/x-www-form-urlencoded; charset=utf-8", "client", "encoded%2Bcredential", "", 200},
		{"non-form", goodForm, "application/json", "", "", "invalid_request", 400},
		{"invalid form", goodForm + "&scope=%", "application/x-www-form-urlencoded", "", "", "invalid_request", 400},
		{"missing grant", "scope=orders.read", "application/x-www-form-urlencoded", "", "", "invalid_request", 400},
		{"duplicate scope", goodForm + "&scope=one&scope=two", "application/x-www-form-urlencoded", "", "", "invalid_request", 400},
		{"form client", goodForm + "&client_id=example", "application/x-www-form-urlencoded", "", "", "invalid_request", 400},
		{"unsupported", "grant_type=authorization_code", "application/x-www-form-urlencoded", "", "", "unsupported_grant_type", 400},
		{"missing credentials", goodForm, "application/x-www-form-urlencoded", "", "", "invalid_client", 401},
		{"invalid Basic encoding", goodForm, "application/x-www-form-urlencoded", "%", "encoded", "invalid_client", 401},
		{"wrong credentials", goodForm, "application/x-www-form-urlencoded", "client", "incorrect", "invalid_client", 401},
		{"invalid scopes", goodForm + "&scope=unknown.read", "application/x-www-form-urlencoded", "scope", "synthetic", "invalid_scope", 400},
		{"signing failure", goodForm, "application/x-www-form-urlencoded", "unavailable", "synthetic", "server_error", 500},
	} {
		t.Run(tt.name, func(t *testing.T) {
			request := httptest.NewRequest(http.MethodPost, "/oauth2/token", strings.NewReader(tt.form))
			request.Header.Set("Content-Type", tt.media)
			if tt.user != "" {
				request.SetBasicAuth(tt.user, tt.credential)
			}
			result := httptest.NewRecorder()
			handler.ServeHTTP(result, request)
			if result.Code != tt.status || result.Header().Get("Cache-Control") != "no-store" ||
				(result.Header().Get("WWW-Authenticate") == "Basic") != (tt.status == 401) {
				t.Fatal("unexpected OAuth status or headers")
			}
			if tt.wantError != "" {
				var body responseError
				if json.Unmarshal(result.Body.Bytes(), &body) != nil || body.Code != tt.wantError || body.Description == "" {
					t.Fatal("unexpected public OAuth error")
				}
			} else {
				var body auth.ClientToken
				if json.Unmarshal(result.Body.Bytes(), &body) != nil || body.AccessToken == "" || body.TokenType != "Bearer" || body.ExpiresIn != 900 {
					t.Fatal("unexpected OAuth success response")
				}
			}
		})
	}
}

func TestMountedOAuthRoutes(t *testing.T) {
	mux := http.NewServeMux()
	limiter := testLimiter(t, 1)
	Mount(mux, "https://ward.example/", limiter, func(context.Context, string, string, []string) (auth.ClientToken, error) {
		t.Error("limited request reached the token issuer")
		return auth.ClientToken{}, errors.New("fixture failure")
	}, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusNoContent) }), nil)
	for _, path := range []string{"/.well-known/oauth-authorization-server", "/.well-known/jwks.json"} {
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))
		if path == "/.well-known/jwks.json" && w.Code != http.StatusNoContent {
			t.Fatal("JWKS delegate not mounted")
		}
		if path == "/.well-known/oauth-authorization-server" {
			var payload struct {
				Issuer    string   `json:"issuer"`
				Endpoint  string   `json:"token_endpoint"`
				Supported []string `json:"grant_types_supported"`
			}
			if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &payload) != nil ||
				payload.Issuer != "https://ward.example/" || payload.Endpoint != "https://ward.example/oauth2/token" ||
				!slices.Equal(payload.Supported, []string{"client_credentials"}) {
				t.Fatal("authorization server metadata differs from the issuer configuration")
			}
		}
	}
	if !limiter.Allow() {
		t.Fatal("test limiter did not start with a full bucket")
	}
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/oauth2/token", nil))
	if w.Code != http.StatusTooManyRequests || w.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("readiness of the shared auth limiter was not enforced")
	}
}
