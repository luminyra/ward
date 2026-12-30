package beacon_test

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"uuid"

	"github.com/luminyra/ward/internal/adapter/beacon"
	"github.com/luminyra/ward/internal/application/admission"
)

func TestInvitations(t *testing.T) {
	var confirmations atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "POST" || r.Header.Get("Authorization") != "Bearer key" {
			t.Error("missing authorization or incorrect method")
		}
		var in map[string]string
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
			t.Error(err)
		}
		switch r.URL.Path {
		case "/internal/v1/apps/shop/invitations/reserve":
			if in["requestId"] != "user" {
				t.Error("missing request id")
			}
			if in["code"] != "valid" {
				w.WriteHeader(409)
				return
			}
			io.WriteString(w, `{"reservationId":"id"}`)
		case "/internal/v1/apps/shop/invitations/confirm", "/internal/v1/apps/shop/invitations/release":
			if in["reservationId"] != "id" || in["userId"] != "user" {
				t.Error("wrong reservation or user")
			}
			if r.URL.Path == "/internal/v1/apps/shop/invitations/confirm" && confirmations.Add(1) == 1 {
				w.WriteHeader(503)
				return
			}
			io.WriteString(w, `{"ok":true}`)
		default:
			t.Error("unexpected app or action")
			w.WriteHeader(404)
		}
	}))
	defer server.Close()
	client, err := beacon.New(server.URL, `{"shop":"key"}`)
	if err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	if _, err := client.Reserve(ctx, "other", "valid", "ada", "user"); !errors.Is(err, admission.ErrUnavailable) {
		t.Fatal(err)
	}
	if _, err := client.Reserve(ctx, "shop", "bad", "ada", "user"); !errors.Is(err, admission.ErrInvalid) {
		t.Fatal(err)
	}
	id, err := client.Reserve(ctx, "shop", "valid", "ada", "user")
	if err != nil || id != "id" {
		t.Fatal(err)
	}
	if err := client.Confirm(ctx, "shop", id, "user"); err != nil || confirmations.Load() != 2 {
		t.Fatal(err)
	}
	if err := client.Release(ctx, "shop", id, "user"); err != nil {
		t.Fatal(err)
	}
}

// The key of a hold is the same for a holder each time, differs between
// holders and apps, and does not show who they are.
func TestReserveNamesTheHolder(t *testing.T) {
	var keys []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		keys = append(keys, r.Header.Get("Idempotency-Key"))
		_, _ = io.WriteString(w, `{"reservationId":"id"}`)
	}))
	defer server.Close()
	client, err := beacon.New(server.URL, `{"shop":"key","blog":"other key"}`)
	if err != nil {
		t.Fatal(err)
	}
	for _, by := range [][3]string{{"shop", "email:ada@example.test", "u1"}, {"shop", "email:ada@example.test", "u2"}, {"shop", "email:eve@example.test", "u3"}, {"blog", "email:ada@example.test", "u4"}} {
		if _, err := client.Reserve(t.Context(), by[0], "code", by[1], by[2]); err != nil {
			t.Fatal(err)
		}
	}
	if keys[0] != keys[1] || keys[0] == keys[2] || keys[0] == keys[3] || len(keys[0]) != 64 {
		t.Fatalf("keys %q", keys)
	}
}

// Only Beacon's own word that a confirmation can never succeed is final.
func TestConfirmAnswers(t *testing.T) {
	for name, tc := range map[string]struct {
		status int
		body   string
		want   error
	}{
		"confirmed":         {200, `{"ok":true}`, nil},
		"taken":             {409, `{"error":"invitation conflict"}`, beacon.ErrRefused},
		"unknown":           {404, `{"error":"unavailable"}`, beacon.ErrRefused},
		"malformed":         {400, `{"error":"invalid request"}`, beacon.ErrRefused},
		"a proxy's 404":     {404, `not found`, admission.ErrUnavailable},
		"another conflict":  {409, `{"error":"enrollment conflicts with the deployment configuration"}`, admission.ErrUnavailable},
		"a wrong key":       {401, `{"error":"unauthorized"}`, admission.ErrUnavailable},
		"not enrolled":      {403, `{"error":"forbidden"}`, admission.ErrUnavailable},
		"down":              {503, ``, admission.ErrUnavailable},
		"a proxy's own 200": {200, `<html>`, admission.ErrUnavailable},
	} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(tc.status)
			_, _ = io.WriteString(w, tc.body)
		}))
		client, err := beacon.New(server.URL, `{"shop":"key"}`)
		if err != nil {
			t.Fatal(err)
		}
		if err := client.Confirm(t.Context(), "shop", "id", "user"); !errors.Is(err, tc.want) {
			t.Errorf("%s: %v, want %v", name, err, tc.want)
		}
		server.Close()
	}
}

func TestTokens(t *testing.T) {
	id := uuid.NewV7()
	for _, bad := range []string{`{`, `[]`, `{"` + id.String() + `":SECRET}`, `{"a":1}`, `"SECRET"`} {
		if _, err := beacon.New("http://beacon", bad); err == nil || strings.Contains(err.Error(), "SECRET") {
			t.Errorf("%s: %v", bad, err)
		}
	}
	for tokens, want := range map[string]bool{"": false, " ": false, "{}": false, `{"` + id.String() + `":""}`: false, `{"` + id.String() + `":"key"}`: true} {
		client, err := beacon.New("http://beacon", tokens)
		if err != nil || client.Configured(id) != want {
			t.Errorf("%q: %v, configured %t", tokens, err, !want)
		}
	}
	if client, _ := beacon.New("", `{"`+id.String()+`":"key"}`); client.Configured(id) {
		t.Error("configured without a URL")
	}
}
