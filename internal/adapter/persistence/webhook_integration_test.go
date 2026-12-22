//go:build integration

package persistence_test

import (
	"errors"
	"slices"
	"testing"
	"time"
	"uuid"

	"github.com/luminyra/cask/casktest"
	"github.com/luminyra/ward/internal/adapter/persistence"
	"github.com/luminyra/ward/internal/adapter/persistence/migrations"
	"github.com/luminyra/ward/internal/domain/app"
)

func TestWebhooks(t *testing.T) {
	db := casktest.Open(t, "WARD_TEST_DATABASE_URL", migrations.FS)
	hooks := persistence.NewWebhookRepository(db)
	ctx := t.Context()
	shop, blog := newApp(t, db), newApp(t, db)
	now := time.Now().UTC().Truncate(time.Microsecond)

	add := func(appID uuid.UUID, spec app.WebhookSpec) *app.Webhook {
		t.Helper()
		w, err := app.NewWebhook(uuid.NewV7(), appID, spec, true, now)
		if err != nil {
			t.Fatal(err)
		}
		if err := hooks.Add(ctx, w); err != nil {
			t.Fatal(err)
		}
		return w
	}
	first := add(shop.ID(), app.WebhookSpec{URL: "https://shop.example.com/hooks"})
	second := add(shop.ID(), app.WebhookSpec{URL: "http://chat/hooks", EventTypes: []string{"session.*", "user.deleted"}, Description: "chat"})

	got, err := hooks.Get(ctx, shop.ID(), second.ID())
	if err != nil || got.URL() != "http://chat/hooks" || !slices.Equal(got.EventTypes(), []string{"session.*", "user.deleted"}) ||
		got.Description() != "chat" || got.Secret() != second.Secret() || !got.CreatedAt().Equal(now) {
		t.Fatalf("got %+v, %v", got, err)
	}
	if _, err := hooks.Get(ctx, blog.ID(), second.ID()); !errors.Is(err, app.ErrWebhookNotFound) {
		t.Fatalf("another app's webhook: %v", err)
	}
	if byID, err := hooks.ByID(ctx, first.ID()); err != nil || byID.AppID() != shop.ID() {
		t.Fatalf("by ID: %v, %v", byID, err)
	}
	if _, err := hooks.ByID(ctx, uuid.NewV7()); !errors.Is(err, app.ErrWebhookNotFound) {
		t.Fatalf("an unknown ID: %v", err)
	}
	list, err := hooks.List(ctx, shop.ID())
	if err != nil || len(list) != 2 || list[0].ID() != first.ID() || list[1].ID() != second.ID() {
		t.Fatalf("list: %v, %v", list, err)
	}
	if list, err := hooks.List(ctx, blog.ID()); err != nil || len(list) != 0 {
		t.Fatalf("another app's list: %v, %v", list, err)
	}

	var rotated string
	err = hooks.Update(ctx, shop.ID(), first.ID(), func(w *app.Webhook) error {
		rotated = w.RotateSecret(now)
		w.SetEnabled(false, now)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	got, _ = hooks.Get(ctx, shop.ID(), first.ID())
	if got.Enabled() || !slices.Equal(got.Secrets(now), []string{rotated, first.Secret()}) {
		t.Fatalf("updated: %+v", got)
	}
	failure := errors.New("rejected")
	if err := hooks.Update(ctx, shop.ID(), first.ID(), func(*app.Webhook) error { return failure }); !errors.Is(err, failure) {
		t.Fatal("an update's failure was lost")
	}
	if err := hooks.Update(ctx, blog.ID(), first.ID(), func(*app.Webhook) error { return nil }); !errors.Is(err, app.ErrWebhookNotFound) {
		t.Fatalf("another app updated it: %v", err)
	}

	if err := hooks.Delete(ctx, blog.ID(), first.ID()); !errors.Is(err, app.ErrWebhookNotFound) {
		t.Fatalf("another app deleted it: %v", err)
	}
	if err := hooks.Delete(ctx, shop.ID(), first.ID()); err != nil {
		t.Fatal(err)
	}
	if _, err := hooks.Get(ctx, shop.ID(), first.ID()); !errors.Is(err, app.ErrWebhookNotFound) {
		t.Fatalf("deleted: %v", err)
	}

	unknown, _ := app.NewWebhook(uuid.NewV7(), uuid.NewV7(), app.WebhookSpec{URL: "https://x.example.com/hooks"}, true, now)
	if err := hooks.Add(ctx, unknown); !errors.Is(err, app.ErrNotFound) {
		t.Fatalf("an unknown app's webhook: %v", err)
	}
	for range app.MaxWebhooks - 1 {
		add(blog.ID(), app.WebhookSpec{URL: "https://blog.example.com/hooks"})
	}
	add(blog.ID(), app.WebhookSpec{URL: "https://blog.example.com/hooks"})
	extra, _ := app.NewWebhook(uuid.NewV7(), blog.ID(), app.WebhookSpec{URL: "https://blog.example.com/hooks"}, true, now)
	if err := hooks.Add(ctx, extra); !errors.Is(err, app.ErrTooManyWebhooks) {
		t.Fatalf("one too many: %v", err)
	}
}
