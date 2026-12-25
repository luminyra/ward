package authz

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/luminyra/seal/workload"
)

// Access tokens go to an HTTPS origin, or to loopback, and nowhere else.
func TestOrigins(t *testing.T) {
	for _, origin := range []string{"", "http://example.com", "https://user@example.com", "https://example.com/path", "file:///tmp"} {
		if _, err := NewClient(origin); err == nil {
			t.Errorf("accepted %s", origin)
		}
	}
	for _, origin := range []string{"https://ward.example.com/", "http://127.0.0.1:8080", "http://[::1]:8080", "http://localhost"} {
		if _, err := NewClient(origin); err != nil {
			t.Errorf("%s: %v", origin, err)
		}
	}
	for _, origin := range []string{"", "ftp://x", "https://x/path", "https://u@x"} {
		if _, err := NewClientWith(origin, http.DefaultClient); err == nil {
			t.Error("accepted", origin)
		}
	}
	if _, err := NewClientWith("http://ward", http.DefaultClient); err != nil {
		t.Error(err)
	}
	if _, err := NewClientWith("https://x", nil); err == nil {
		t.Error("accepted a nil client")
	}
}

// What the server answers decides what a consumer does: it stops on
// everything but an answer, and only a refusal is the caller's fault.
func TestClientAnswers(t *testing.T) {
	const off = `{"status":404,"code":"NOT_FOUND","details":[{"@type":"type.googleapis.com/google.rpc.ErrorInfo","reason":"AUTHZ_DISABLED","domain":"ward.luminyra.dev"}]}`
	for name, tc := range map[string]struct {
		status int
		body   string
		want   error
		not    []error
	}{
		"answer":        {200, `{"caller":{"id":"u"}}`, nil, nil},
		"not JSON":      {200, `bad`, ErrUnavailable, []error{ErrDenied, ErrDisabled}},
		"bad request":   {400, ``, ErrInvalid, []error{ErrUnavailable}},
		"no session":    {401, ``, ErrDenied, []error{ErrUnavailable}},
		"wrong service": {403, ``, ErrDenied, []error{ErrUnavailable}},
		"off":           {404, off, ErrDisabled, []error{ErrDenied}},
		"no ward":       {404, `<html>`, ErrUnavailable, []error{ErrDenied, ErrDisabled}},
		"no such route": {404, `{"details":[{"reason":"NOT_FOUND"}]}`, ErrUnavailable, []error{ErrDenied, ErrDisabled}},
		"over budget":   {429, ``, ErrRateLimited, []error{ErrDenied, ErrDisabled}},
		"redirect":      {302, ``, ErrUnavailable, []error{ErrDenied}},
		"failure":       {503, ``, ErrUnavailable, []error{ErrDenied, ErrDisabled, ErrRateLimited}},
	} {
		t.Run(name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != Prefix+"principals" || r.Method != http.MethodPost || r.Header.Get("Authorization") != "Bearer token" {
					t.Error("unexpected request", r.Method, r.URL)
				}
				w.Header().Set("Location", "/elsewhere")
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(tc.body))
			}))
			defer srv.Close()
			c, err := NewClient(srv.URL)
			if err != nil {
				t.Fatal(err)
			}
			p, err := c.Principals(t.Context(), "token")
			if !errors.Is(err, tc.want) || tc.want == nil && p.Caller.ID != "u" {
				t.Fatalf("got %+v, %v", p, err)
			}
			for _, not := range tc.not {
				if errors.Is(err, not) {
					t.Errorf("%v is %v", err, not)
				}
			}
		})
	}
	// Both stop a consumer that knows only ErrUnavailable, and the message
	// names the setting.
	if !errors.Is(ErrDisabled, ErrUnavailable) || !errors.Is(ErrRateLimited, ErrUnavailable) || !strings.Contains(ErrDisabled.Error(), "authz.enabled") {
		t.Error(ErrDisabled, ErrRateLimited)
	}
	c, _ := NewClient("http://127.0.0.1:1")
	if _, err := c.Principals(t.Context(), "token", make([]string, MaxPrincipals+1)...); !errors.Is(err, ErrInvalid) {
		t.Error("too many:", err)
	}
}

// The handler serves the named services alone, and asks for a token before
// anything else is read.
func TestHandlerCallers(t *testing.T) {
	authenticate := func(context.Context, string) (Actor, error) { return Actor{}, ErrUnavailable }
	ask := func(h http.Handler, caller, authorization string) int {
		t.Helper()
		r := httptest.NewRequest(http.MethodPost, Prefix+"principals", nil)
		if authorization != "" {
			r.Header.Set("Authorization", authorization)
		}
		if caller != "" {
			r = r.WithContext(workload.WithCaller(r.Context(), workload.Caller{Service: caller}))
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Header().Get("Cache-Control") != "no-store" {
			t.Error("may be cached")
		}
		return w.Code
	}
	h := NewHandler(nil, authenticate, slog.New(slog.DiscardHandler), "coffer", "atoll")
	for caller, want := range map[string]int{"": 401, "lark": 403, "ward": 403, "coffer": 503, "atoll": 503} {
		if got := ask(h, caller, "Bearer token"); got != want {
			t.Errorf("caller %q: %d, want %d", caller, got, want)
		}
	}
	for _, authorization := range []string{"", "Bearer ", "Basic dTpw", "token"} {
		if got := ask(h, "coffer", authorization); got != 401 {
			t.Errorf("authorization %q: %d", authorization, got)
		}
	}
	// Without an identity, ward cannot tell services apart.
	if got := ask(NewHandler(nil, authenticate, slog.New(slog.DiscardHandler)), "", "Bearer token"); got != 503 {
		t.Errorf("without callers: %d", got)
	}
}

// Nothing is left of the routes that kept delegations and resolved an actor.
func TestHandlerRoutes(t *testing.T) {
	h := NewHandler(nil, func(context.Context, string) (Actor, error) {
		t.Error("asked who the caller is")
		return Actor{}, ErrDenied
	}, nil)
	for _, route := range []string{"GET identity", "POST grants", "GET grants/x", "DELETE grants/x", "POST check", "GET principals"} {
		method, path, _ := strings.Cut(route, " ")
		r := httptest.NewRequest(method, Prefix+path, nil)
		r.Header.Set("Authorization", "Bearer token")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != http.StatusNotFound && w.Code != http.StatusMethodNotAllowed {
			t.Errorf("%s: %d", route, w.Code)
		}
	}
}

// Failures are logged and answered with 503, and a caller over its budget
// with 429, which the client returns as ErrRateLimited.
func TestHandlerFailures(t *testing.T) {
	var logs bytes.Buffer
	h := NewHandler(nil, func(_ context.Context, token string) (Actor, error) {
		switch token {
		case "busy":
			return Actor{}, ErrRateLimited
		case "bad":
			return Actor{}, ErrDenied
		}
		return Actor{}, errors.New("database down")
	}, slog.New(slog.NewTextHandler(&logs, nil)))
	srv := httptest.NewServer(h)
	defer srv.Close()
	c, err := NewClient(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.Principals(t.Context(), "busy"); !errors.Is(err, ErrRateLimited) {
		t.Fatalf("rate limited: %v", err)
	}
	if _, err := c.Principals(t.Context(), "bad"); !errors.Is(err, ErrDenied) {
		t.Fatalf("denied: %v", err)
	}
	if logs.Len() != 0 {
		t.Fatalf("a refusal was logged: %s", logs.String())
	}
	if _, err := c.Principals(t.Context(), "token"); !errors.Is(err, ErrUnavailable) || errors.Is(err, ErrRateLimited) {
		t.Fatalf("down: %v", err)
	}
	if got := logs.String(); !strings.Contains(got, "database down") || !strings.Contains(got, Prefix+"principals") || strings.Contains(got, "token") {
		t.Fatalf("logs: %s", got)
	}
}
