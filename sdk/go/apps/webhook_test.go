package apps_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/luminyra/hail"
	"github.com/luminyra/ward/event"
	ward "github.com/luminyra/ward/sdk/go"
	"github.com/luminyra/ward/sdk/go/apps"
)

func TestWebhook(t *testing.T) {
	told := 0
	h := &apps.Webhook{Events: ward.Events{App: func(context.Context, event.Message[event.AppData]) error { told++; return nil }}}
	body, err := json.Marshal(event.Message[event.AppData]{ID: "evt", Type: event.AppDeleted, Timestamp: time.Now(), Data: event.AppData{AppID: "shop"}})
	if err != nil {
		t.Fatal(err)
	}
	post := func(secret hail.Secret) int {
		t.Helper()
		r := httptest.NewRequest(http.MethodPost, "/hooks/ward", strings.NewReader(string(body)))
		hail.SetHeaders(r.Header, "evt", time.Now(), body, secret)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w.Code
	}
	first, second := hail.NewSecret(), hail.NewSecret()
	check := func(what string, secret hail.Secret, want, events int) {
		t.Helper()
		if got := post(secret); got != want || told != events {
			t.Errorf("%s: %d after %d events", what, got, told)
		}
	}
	check("without a secret", first, http.StatusNotFound, 0)
	if err := h.Apply([]string{first.Encode()}, nil); err != nil {
		t.Fatal(err)
	}
	check("the secret", first, http.StatusNoContent, 1)
	if err := h.Apply([]string{"nonsense"}, nil); err == nil {
		t.Error("took a secret that is none")
	}
	check("after a mistake", first, http.StatusNoContent, 2)
	if err := h.Apply([]string{second.Encode()}, nil); err != nil {
		t.Fatal(err)
	}
	check("the secret from before", first, http.StatusUnauthorized, 2)
	check("the new one", second, http.StatusNoContent, 3)
	if err := h.Apply(nil, nil); err != nil {
		t.Fatal(err)
	}
	check("turned off", second, http.StatusNotFound, 3)
}
