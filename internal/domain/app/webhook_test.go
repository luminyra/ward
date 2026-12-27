package app_test

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"
	"uuid"

	"github.com/luminyra/veto"
	"github.com/luminyra/ward/event"
	"github.com/luminyra/ward/internal/domain/app"
)

func TestNewWebhook(t *testing.T) {
	now := time.Date(2026, 12, 15, 8, 0, 0, 0, time.UTC)
	appID := uuid.NewV7()
	for _, url := range []string{
		"https://shop.example.com/hooks", " http://shop-api/hooks ", "http://127.0.0.1:8080/hooks",
		"http://10.1.2.3/hooks", "http://api.shop.svc/hooks", "http://shop.internal./hooks",
	} {
		w, err := app.NewWebhook(uuid.NewV7(), appID, app.WebhookSpec{URL: url}, false, now)
		if err != nil || w.URL() != strings.TrimSpace(url) || !strings.HasPrefix(w.Secret(), "whsec_") || w.Enabled() || w.Takes(event.UserCreated) {
			t.Fatalf("%s: %v %+v", url, err, w)
		}
	}
	w, err := app.NewWebhook(uuid.NewV7(), appID, app.WebhookSpec{
		URL: "https://chat.example.com/hooks", EventTypes: []string{" session.* ", "user.deleted", "session.*", ""}, Description: " chat ",
	}, true, now)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(w.EventTypes(), []string{"session.*", "user.deleted"}) || w.Description() != "chat" || w.AppID() != appID ||
		!w.CreatedAt().Equal(now) || !w.UpdatedAt().Equal(now) {
		t.Fatalf("spec: %+v", w.Spec())
	}
	for typ, want := range map[event.Type]bool{
		event.SessionEnded: true, event.SessionPushTokensChanged: true, event.UserDeleted: true, event.UserCreated: false,
	} {
		if w.Takes(typ) != want {
			t.Errorf("takes %s: %v", typ, !want)
		}
	}
	for name, spec := range map[string]app.WebhookSpec{
		"no URL":         {},
		"http in public": {URL: "http://shop.example.com/hooks"},
		"credentials":    {URL: "https://user:pw@shop.example.com/hooks"},
		"fragment":       {URL: "https://shop.example.com/hooks#x"},
		"unknown type":   {URL: "https://shop.example.com/hooks", EventTypes: []string{"order.created"}},
		"its own end":    {URL: "https://shop.example.com/hooks", EventTypes: []string{"app.deleted"}},
		"unknown prefix": {URL: "https://shop.example.com/hooks", EventTypes: []string{"order.*"}},
		"long text":      {URL: "https://shop.example.com/hooks", Description: strings.Repeat("x", 201)},
		"opaque":         {URL: "https:shop.example.com"},
		"another scheme": {URL: "ftp://shop.internal/hooks"},
	} {
		_, err := app.NewWebhook(uuid.NewV7(), appID, spec, true, now)
		if _, ok := errors.AsType[*veto.Error](err); !ok {
			t.Errorf("%s: %v", name, err)
		}
	}
	many := app.WebhookSpec{URL: "https://shop.example.com/hooks"}
	for i := range 21 {
		many.EventTypes = append(many.EventTypes, "user."+strings.Repeat("d", i)+"*")
	}
	if _, err := app.NewWebhook(uuid.NewV7(), appID, many, true, now); err == nil {
		t.Error("21 event types were accepted")
	}
	if !app.ValidEventPattern("*") || !app.ValidEventPattern("app.deleted") || app.ValidEventPattern("") {
		t.Error("ValidEventPattern")
	}
}

func TestWebhookChanges(t *testing.T) {
	now := time.Date(2026, 12, 15, 8, 0, 0, 0, time.UTC)
	w, err := app.NewWebhook(uuid.NewV7(), uuid.NewV7(), app.WebhookSpec{URL: "https://shop.example.com/hooks"}, true, now)
	if err != nil {
		t.Fatal(err)
	}
	first := w.Secret()
	if got := w.Secrets(now); !slices.Equal(got, []string{first}) {
		t.Fatalf("secrets: %v", got)
	}
	later := now.Add(time.Hour)
	second := w.RotateSecret(later)
	if second == first || w.Secret() != second {
		t.Fatal("no new secret")
	}
	if got := w.Secrets(later); !slices.Equal(got, []string{second, first}) {
		t.Fatalf("while rotating: %v", got)
	}
	if prev, until := w.PreviousSecret(); prev != first || !until.Equal(later.Add(app.RotationOverlap)) {
		t.Fatalf("previous: %s %v", prev, until)
	}
	if got := w.Secrets(later.Add(app.RotationOverlap)); !slices.Equal(got, []string{second}) {
		t.Fatalf("after the overlap: %v", got)
	}

	w.SetEnabled(false, later)
	if w.Enabled() || w.Takes(event.UserCreated) {
		t.Fatal("a disabled webhook takes events")
	}
	w.SetEnabled(false, later.Add(time.Hour))
	if !w.UpdatedAt().Equal(later) {
		t.Fatal("disabling twice changed the webhook")
	}
	w.SetEnabled(true, later)
	if err := w.Update(app.WebhookSpec{URL: "http://chat/hooks", EventTypes: []string{"session.ended"}}, later); err != nil {
		t.Fatal(err)
	}
	if w.URL() != "http://chat/hooks" || !w.Takes(event.SessionEnded) || w.Takes(event.UserCreated) {
		t.Fatalf("updated: %+v", w.Spec())
	}
	if err := w.Update(app.WebhookSpec{URL: "nope"}, later); err == nil || w.URL() != "http://chat/hooks" {
		t.Fatal("a refused update changed the webhook")
	}
	restored := app.RestoreWebhook(w.ID(), w.AppID(), w.Spec(), true, "whsec_a", "whsec_b", later, now, later)
	if !restored.Enabled() || restored.Secret() != "whsec_a" || !slices.Equal(restored.Secrets(now), []string{"whsec_a", "whsec_b"}) {
		t.Fatalf("restored: %+v", restored)
	}
}
