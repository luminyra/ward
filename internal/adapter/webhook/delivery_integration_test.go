//go:build integration

package webhook_test

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
	"uuid"

	"github.com/luminyra/cask"
	"github.com/luminyra/dove"
	"github.com/luminyra/hail"
	"github.com/luminyra/ward/internal/adapter/persistence"
	"github.com/luminyra/ward/internal/adapter/persistence/dbtest"
	"github.com/luminyra/ward/internal/adapter/webhook"
	"github.com/luminyra/ward/internal/domain/app"
)

func message(appID uuid.UUID, key string) dove.Message {
	return dove.Message{Topic: webhook.Topic, Key: key, Payload: []byte(`{"type":"user.created"}`),
		Headers: map[string]string{"ward-app-id": appID.String(), "ward-event-type": "user.created"}}
}

func queued(t *testing.T, db *cask.DB) int {
	t.Helper()
	var n int
	if err := db.Pool().QueryRowContext(t.Context(), `SELECT count(*) FROM webhooks`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// A webhook is staged in the transaction of the change, only for an app
// with a webhook, and sent to it; deleting the app drops what it has left.
func TestQueueAndDispatcherAsWardRunsThem(t *testing.T) {
	db := dbtest.DB(t)
	ctx := t.Context()
	got := make(chan string, 10)
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		got <- r.Header.Get("Webhook-Id") + " " + string(body)
	}))
	defer backend.Close()

	repo := persistence.NewAppRepository(db)
	hooked, _ := newApp(t, backend.URL+"/hooks")
	quiet, _ := newApp(t, "")
	for _, a := range []*app.App{hooked, quiet} {
		if err := repo.Add(ctx, a); err != nil {
			t.Fatal(err)
		}
	}
	q, err := webhook.NewQueue(db)
	if err != nil {
		t.Fatal(err)
	}
	publisher := webhook.NewPublisher(q)
	// A rolled back change stages nothing.
	_ = db.Tx(ctx, func(ctx context.Context) error {
		if err := publisher.Publish(ctx, message(hooked.ID(), "user-0")); err != nil {
			t.Fatal(err)
		}
		return context.Canceled
	})
	if err := db.Tx(ctx, func(ctx context.Context) error {
		return publisher.Publish(ctx, message(hooked.ID(), "user-1"), message(quiet.ID(), "user-2"))
	}); err != nil {
		t.Fatal(err)
	}
	if n := queued(t, db); n != 1 {
		t.Fatalf("%d queued, want the one of the app with a webhook", n)
	}

	dispatcher, err := webhook.NewDispatcher(q, repo, slog.New(slog.DiscardHandler), hail.DispatcherConfig{Interval: 20 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	if err := dispatcher.Start(ctx); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = dispatcher.Close() }()
	select {
	case d := <-got:
		if len(d) < 2 || d[len(d)-len(`{"type":"user.created"}`):] != `{"type":"user.created"}` {
			t.Fatalf("got %q", d)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("no webhook arrived")
	}
	if err := dispatcher.Shutdown(ctx); err != nil {
		t.Fatal(err)
	}

	if err := db.Tx(ctx, func(ctx context.Context) error {
		return publisher.Publish(ctx, message(hooked.ID(), "user-3"))
	}); err != nil {
		t.Fatal(err)
	}
	if err := webhook.NewApps(repo, q).Delete(ctx, hooked.ID(), func(*app.App) error { return nil }); err != nil {
		t.Fatal(err)
	}
	if n := queued(t, db); n != 0 {
		t.Fatalf("%d queued after the app was deleted", n)
	}
}
