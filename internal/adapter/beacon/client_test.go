package beacon_test

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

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
	client := beacon.New(server.URL, `{"shop":"key"}`)
	ctx := t.Context()
	if _, err := client.Reserve(ctx, "other", "valid", "user"); !errors.Is(err, admission.ErrUnavailable) {
		t.Fatal(err)
	}
	if _, err := client.Reserve(ctx, "shop", "bad", "user"); !errors.Is(err, admission.ErrInvalid) {
		t.Fatal(err)
	}
	id, err := client.Reserve(ctx, "shop", "valid", "user")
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
