package authz

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestTrustedOrigins(t *testing.T) {
	for _, origin := range []string{"", "http://example.com", "https://user@example.com", "https://example.com/path", "file:///tmp"} {
		if _, err := Handler(nil, nil, origin); err == nil {
			t.Errorf("accepted %s", origin)
		}
	}
	h, err := Handler(nil, func(context.Context, string) (Actor, error) { return Actor{}, ErrUnavailable }, "https://coffer.example.com/")
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(h)
	defer srv.Close()
	c, err := NewClient(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	if _, err := c.Current(ctx, ""); !errors.Is(err, ErrDenied) {
		t.Fatal(err)
	}
	if _, err := c.Current(ctx, "valid"); !errors.Is(err, ErrUnavailable) {
		t.Fatal(err)
	}
	if _, err := c.Get(ctx, "token", "../"); !errors.Is(err, ErrInvalid) {
		t.Fatal(err)
	}
	if _, err := c.Revoke(ctx, "token", "bad"); !errors.Is(err, ErrInvalid) {
		t.Fatal(err)
	}
	if _, err := c.Create(ctx, "token", Request{Expires: time.Date(10000, 1, 1, 0, 0, 0, 0, time.UTC)}); !errors.Is(err, ErrInvalid) {
		t.Fatal(err)
	}
}

func TestOwnerFailures(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/credentials/redirect":
			http.Redirect(w, r, "/unexpected", http.StatusFound)
		case "/unexpected":
			t.Error("followed redirect")
		case "/v1/credentials/broken":
			w.Write([]byte("{"))
		case "/v1/credentials/disabled":
			w.Write([]byte(`{"id":"disabled","active":false}`))
		case "/v1/credentials/mismatch":
			w.Write([]byte(`{"id":"other","active":true}`))
		case Prefix + "identity":
			w.Write([]byte("bad"))
		default:
			w.WriteHeader(500)
		}
	}))
	defer server.Close()
	c, err := NewClient(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	h := handler{coffer: c}
	for id, want := range map[string]error{"redirect": ErrUnavailable, "broken": ErrUnavailable, "disabled": ErrDenied, "mismatch": ErrDenied, "offline": ErrUnavailable} {
		if got := h.owns(t.Context(), "token", id); !errors.Is(got, want) {
			t.Error(id, got)
		}
	}
	if _, err := c.Current(t.Context(), "token"); !errors.Is(err, ErrUnavailable) {
		t.Fatal(err)
	}
	server.Close()
	if err := h.owns(t.Context(), "token", "offline"); !errors.Is(err, ErrUnavailable) {
		t.Error(err)
	}
}
