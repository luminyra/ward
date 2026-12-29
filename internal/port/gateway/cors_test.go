package gateway

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"uuid"

	"github.com/luminyra/ward/internal/port/rpc"
)

type origins func(appID uuid.UUID, origin string) (bool, error)

func (f origins) OriginAllowed(_ context.Context, appID uuid.UUID, origin string) (bool, error) {
	return f(appID, origin)
}

func TestCORS(t *testing.T) {
	const site, evil = "https://shop.example.com", "https://evil.example.com"
	shopID := uuid.NewV7()
	shop := shopID.String()
	policy := origins(func(appID uuid.UUID, origin string) (bool, error) {
		if origin == "https://broken.example.com" {
			return false, errors.New("database down")
		}
		return origin == site && (appID == uuid.UUID{} || appID == shopID), nil
	})
	reached := 0
	h := CORS(policy, slog.New(slog.DiscardHandler), nil)(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		reached++
		w.WriteHeader(http.StatusOK)
	}))

	serve := func(method, origin, app, preflight string) *httptest.ResponseRecorder {
		r := httptest.NewRequestWithContext(t.Context(), method, "/v1/users:register", nil)
		if origin != "" {
			r.Header.Set("Origin", origin)
		}
		if app != "" {
			r.Header.Set("X-Ward-App", app)
		}
		if preflight != "" {
			r.Header.Set("Access-Control-Request-Method", preflight)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}

	if w := serve(http.MethodPost, "", "", ""); w.Code != http.StatusOK || w.Header().Get("Access-Control-Allow-Origin") != "" {
		t.Fatal("a request without Origin did not pass through untouched")
	}
	w := serve(http.MethodOptions, site, "", http.MethodPost)
	if w.Code != http.StatusNoContent || w.Header().Get("Access-Control-Allow-Origin") != site ||
		w.Header().Get("Access-Control-Allow-Headers") != "Authorization, Content-Type, X-Invite-Code, X-Ward-App, X-Ward-For-App" ||
		w.Header().Get("Access-Control-Allow-Credentials") != "true" {
		t.Fatalf("preflight: %d %v", w.Code, w.Header())
	}
	w = serve(http.MethodPost, site, shop, "")
	if w.Code != http.StatusOK || w.Header().Get("Access-Control-Allow-Origin") != site {
		t.Fatalf("allowed request: %d %v", w.Code, w.Header())
	}

	for name, tc := range map[string]struct {
		method, origin, app, preflight string
		code                           int
		reason                         string
	}{
		"preflight from unknown origin": {http.MethodOptions, evil, "", http.MethodPost, http.StatusForbidden, "ORIGIN_NOT_ALLOWED"},
		"request from unknown origin":   {http.MethodPost, evil, shop, "", http.StatusForbidden, "ORIGIN_NOT_ALLOWED"},
		"origin of another app":         {http.MethodPost, site, uuid.NewV7().String(), "", http.StatusForbidden, "ORIGIN_NOT_ALLOWED"},
		"malformed app":                 {http.MethodPost, site, "shop", "", http.StatusForbidden, "ORIGIN_NOT_ALLOWED"},
		"request without an app":        {http.MethodPost, site, "", "", http.StatusForbidden, "ORIGIN_NOT_ALLOWED"},
		"lookup failure":                {http.MethodPost, "https://broken.example.com", shop, "", http.StatusServiceUnavailable, "ORIGIN_CHECK_FAILED"},
	} {
		w := serve(tc.method, tc.origin, tc.app, tc.preflight)
		if w.Code != tc.code || w.Header().Get("Access-Control-Allow-Origin") != "" {
			t.Errorf("%s: got %d %v", name, w.Code, w.Header())
		}
		if !isProblem(w, tc.reason) {
			t.Errorf("%s: body %q is not a %s problem", name, w.Body.String(), tc.reason)
		}
	}
	if reached != 2 {
		t.Fatalf("the gateway saw %d requests, want 2", reached)
	}
}

// isProblem reports whether w holds problem details with the reason.
func isProblem(w *httptest.ResponseRecorder, reason string) bool {
	return w.Header().Get("Content-Type") == "application/problem+json" && strings.Contains(w.Body.String(), `"`+reason+`"`)
}

// A browser may carry a user's access token and no other credential.
func TestCORSCredentials(t *testing.T) {
	policy := origins(func(uuid.UUID, string) (bool, error) { return true, nil })
	h := CORS(policy, slog.New(slog.DiscardHandler), nil)(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	for authorization, code := range map[string]int{
		"Bearer header.claims.signature": http.StatusOK,
		"bearer header.claims.signature": http.StatusOK,
		"Bearer sk_secret":               http.StatusForbidden,
		"Bearer sk_a.b.c":                http.StatusForbidden,
		"Bearer operator-token":          http.StatusForbidden,
		"Basic header.claims.signature":  http.StatusForbidden,
	} {
		r := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/v1/me", nil)
		r.Header.Set("Origin", "https://shop.example.com")
		r.Header.Set(rpc.AppHeader, uuid.NewV7().String())
		r.Header.Set("Authorization", authorization)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != code || code == http.StatusForbidden && !isProblem(w, "CREDENTIAL_NOT_ALLOWED") {
			t.Errorf("%s: got %d %s", authorization, w.Code, w.Body)
		}
	}
}

type denied struct{}

func (denied) Allow(string) bool { return false }

func TestLimitDeniedOriginsExceptPreflight(t *testing.T) {
	policy := origins(func(uuid.UUID, string) (bool, error) { return false, nil })
	h := CORS(policy, slog.New(slog.DiscardHandler), denied{})(http.NotFoundHandler())
	for _, method := range []string{"OPTIONS", "POST"} {
		r := httptest.NewRequest(method, "/", nil)
		r.Header.Set("Origin", "https://shop.test")
		r.Header.Set("Access-Control-Request-Method", "POST")
		r.Header.Set(rpc.AppHeader, uuid.NewV7().String())
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if method == "OPTIONS" && w.Code != 403 || method == "POST" && w.Code != 429 {
			t.Errorf("%s: %d", method, w.Code)
		}
	}
}
