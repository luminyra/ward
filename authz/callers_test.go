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
	"time"

	"github.com/luminyra/seal/workload"
)

func TestHandlerCallers(t *testing.T) {
	coffer, err := NewClientWith("http://coffer", http.DefaultClient)
	if err != nil {
		t.Fatal(err)
	}
	h := NewHandler(nil, func(context.Context, string) (Actor, error) { return Actor{}, ErrUnavailable }, coffer, nil, "coffer", "atoll")
	for caller, want := range map[string]int{"": 401, "lark": 403, "atoll": 503} {
		r := httptest.NewRequest("GET", Prefix+"identity", nil)
		r.Header.Set("Authorization", "Bearer token")
		if caller != "" {
			r = r.WithContext(workload.WithCaller(r.Context(), workload.Caller{Service: caller}))
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != want {
			t.Error(caller, w.Code)
		}
	}
	for _, origin := range []string{"", "ftp://x", "https://x/path", "https://u@x"} {
		if _, err := NewClientWith(origin, http.DefaultClient); err == nil {
			t.Error("accepted", origin)
		}
	}
	if _, err := NewClientWith("https://x", nil); err == nil {
		t.Error("accepted a nil client")
	}
}

// Failures to decide are logged and answered with 503, and a caller over
// its budget with 429, which the client returns as ErrRateLimited.
func TestHandlerFailures(t *testing.T) {
	coffer, err := NewClientWith("http://coffer", http.DefaultClient)
	if err != nil {
		t.Fatal(err)
	}
	var logs bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&logs, nil))
	h := NewHandler(nil, func(_ context.Context, token string) (Actor, error) {
		if token == "busy" {
			return Actor{}, ErrRateLimited
		}
		return Actor{}, errors.New("database down")
	}, coffer, logger)
	srv := httptest.NewServer(h)
	defer srv.Close()
	c, err := NewClient(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.Current(t.Context(), "busy"); !errors.Is(err, ErrRateLimited) || !errors.Is(err, ErrUnavailable) {
		t.Fatalf("rate limited: %v", err)
	}
	if logs.Len() != 0 {
		t.Fatalf("a rate limit was logged: %s", logs.String())
	}
	if _, err := c.Current(t.Context(), "token"); !errors.Is(err, ErrUnavailable) || errors.Is(err, ErrRateLimited) {
		t.Fatalf("down: %v", err)
	}
	if got := logs.String(); !strings.Contains(got, "database down") || !strings.Contains(got, Prefix+"identity") || strings.Contains(got, "token") {
		t.Fatalf("logs: %s", got)
	}
}

// A delegation may not outlast MaxLifetime.
func TestCreateBoundsLifetime(t *testing.T) {
	r := Request{
		Target: "coffer", Resource: "0193f0c2-0000-7000-8000-0000000000bb", Action: Issues, Repository: "123",
		Subject: "0193f0c2-0000-7000-8000-0000000000cc",
		Expires: time.Now().Add(MaxLifetime + time.Hour),
	}
	if _, err := (handler{}).create(t.Context(), Actor{Manager: true}, "token", r); !errors.Is(err, ErrInvalid) {
		t.Fatalf("a delegation past MaxLifetime: %v", err)
	}
}
