//go:build integration

package webhook_test

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
	"uuid"

	"github.com/luminyra/cask"
	"github.com/luminyra/cask/casktest"
	"github.com/luminyra/hail"
	"github.com/luminyra/ward/internal/adapter/persistence"
	"github.com/luminyra/ward/internal/adapter/persistence/migrations"
	"github.com/luminyra/ward/internal/adapter/webhook"
	"github.com/luminyra/ward/internal/domain/app"
	"github.com/luminyra/ward/pkg/clock"
)

func queued(t *testing.T, db *cask.DB) int {
	t.Helper()
	var n int
	if err := db.Pool().QueryRowContext(t.Context(), `SELECT count(*) FROM webhooks`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// A webhook is staged in the transaction of the change, once for each of
// the app's webhooks that takes it, and sent to each; deleting a webhook, or
// its app, drops what it has left.
func TestQueueAndDispatcherAsWardRunsThem(t *testing.T) {
	db := casktest.Open(t, "WARD_TEST_DATABASE_URL", migrations.FS)
	ctx := t.Context()
	got := make(chan string, 10)
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		got <- r.URL.Path + " " + r.Header.Get("Webhook-Id") + " " + string(body)
	}))
	defer backend.Close()

	repo, store := persistence.NewAppRepository(db), persistence.NewWebhookRepository(db)
	hooked, _ := app.New(uuid.NewV7(), "Shop", time.Now())
	quiet, _ := app.New(uuid.NewV7(), "Blog", time.Now())
	for _, a := range []*app.App{hooked, quiet} {
		if err := repo.Add(ctx, a); err != nil {
			t.Fatal(err)
		}
	}
	users := newHook(t, hooked.ID(), backend.URL+"/users", "user.*")
	sessions := newHook(t, hooked.ID(), backend.URL+"/sessions", "session.*")
	for _, w := range []*app.Webhook{users, sessions} {
		if err := store.Add(ctx, w); err != nil {
			t.Fatal(err)
		}
	}
	q, err := webhook.NewQueue(db)
	if err != nil {
		t.Fatal(err)
	}
	webhooks := webhook.NewWebhooks(store, clock.System{})
	publisher := webhook.NewPublisher(q, webhooks)
	// A rolled back change stages nothing.
	_ = db.Tx(ctx, func(ctx context.Context) error {
		if err := publisher.Publish(ctx, message(hooked.ID(), "user.created", "user-0")); err != nil {
			t.Fatal(err)
		}
		return context.Canceled
	})
	if err := db.Tx(ctx, func(ctx context.Context) error {
		return publisher.Publish(ctx, message(hooked.ID(), "user.created", "user-1"), message(quiet.ID(), "user.created", "user-2"))
	}); err != nil {
		t.Fatal(err)
	}
	if n := queued(t, db); n != 1 {
		t.Fatalf("%d queued, want the one of the webhook that takes user events", n)
	}

	dispatcher, err := webhook.NewDispatcher(q, webhooks, slog.New(slog.DiscardHandler), hail.DispatcherConfig{Interval: 20 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	if err := dispatcher.Start(ctx); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = dispatcher.Close() }()
	select {
	case d := <-got:
		if !strings.HasPrefix(d, "/users ") || !strings.HasSuffix(d, `{"type":"user.created"}`) {
			t.Fatalf("got %q", d)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("no webhook arrived")
	}
	if err := dispatcher.Shutdown(ctx); err != nil {
		t.Fatal(err)
	}

	if err := db.Tx(ctx, func(ctx context.Context) error {
		return publisher.Publish(ctx, message(hooked.ID(), "session.ended", "user-3"), message(hooked.ID(), "user.updated", "user-3"))
	}); err != nil {
		t.Fatal(err)
	}
	if n := queued(t, db); n != 2 {
		t.Fatalf("%d queued, want one for each webhook", n)
	}
	if err := webhook.NewRepository(store, q).Delete(ctx, hooked.ID(), sessions.ID()); err != nil {
		t.Fatal(err)
	}
	if n := queued(t, db); n != 1 {
		t.Fatalf("%d queued after a webhook was deleted", n)
	}
	if err := webhook.NewApps(repo, store, q).Delete(ctx, hooked.ID(), func(*app.App) error { return nil }); err != nil {
		t.Fatal(err)
	}
	if n := queued(t, db); n != 0 {
		t.Fatalf("%d queued after the app was deleted", n)
	}
}
