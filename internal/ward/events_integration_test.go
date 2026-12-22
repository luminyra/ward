//go:build integration

package ward

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"log/slog"
	"os"
	"testing"
	"time"
	"uuid"

	"github.com/luminyra/dove"
	"github.com/luminyra/dove/nats"
	"github.com/luminyra/dove/outbox"
	"github.com/luminyra/ward/event"
	"github.com/luminyra/ward/internal/adapter/persistence"
	"github.com/luminyra/ward/internal/adapter/persistence/dbtest"
	"github.com/luminyra/ward/internal/adapter/webhook"
	"github.com/luminyra/ward/pkg/clock"
	wardsdk "github.com/luminyra/ward/sdk"
	natsgo "github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"
)

// An event staged with the change it reports reaches NATS through the
// event outbox, on <prefix>.<type> in a stream ward creates, with its ID as
// the message ID, and the SDK's consumer hands it over; publishing it twice
// keeps it once.
func TestEventsReachNATS(t *testing.T) {
	url := os.Getenv("WARD_TEST_NATS_URL")
	if url == "" {
		t.Fatal("set WARD_TEST_NATS_URL or run make integration")
	}
	conn, err := natsgo.Connect(url)
	if err != nil {
		t.Fatal(err)
	}
	link := natsLink{conn: conn}
	t.Cleanup(func() { _ = link.Close() })
	if link.js, err = jetstream.New(conn); err != nil {
		t.Fatal(err)
	}
	suffix := randomHex(t)
	cfg := NATSConfig{URL: url, Stream: "WARD_TEST_" + suffix, SubjectPrefix: "test" + suffix + ".events", MaxAge: time.Hour}
	t.Cleanup(func() { _ = link.js.DeleteStream(context.Background(), cfg.Stream) })

	db := dbtest.DB(t)
	queue, err := webhook.NewQueue(db)
	if err != nil {
		t.Fatal(err)
	}
	box, err := outbox.New(db.Pool(), outbox.Config{Table: eventTable, Dialect: outbox.Postgres})
	if err != nil {
		t.Fatal(err)
	}
	hooks := webhook.NewWebhooks(persistence.NewWebhookRepository(db), clock.System{})
	pub := webhook.NewPublisher(queue, hooks).WithNATS(box.TxPublisher(db.TxOf), cfg.SubjectPrefix)

	appID, now := uuid.NewV7(), time.Now().UTC().Truncate(time.Second)
	body, err := json.Marshal(event.Message[event.SessionData]{Type: event.SessionEnded, Timestamp: now,
		Data: event.SessionData{AppID: appID.String(), UserID: "u1", SessionID: "s1", Reason: "signed_out"}})
	if err != nil {
		t.Fatal(err)
	}
	staged := dove.Message{ID: uuid.NewV7().String(), Topic: webhook.Topic, Key: "u1", Payload: body,
		Headers: map[string]string{"ward-app-id": appID.String(), "ward-event-type": string(event.SessionEnded)}}
	ctx := t.Context()
	for range 2 {
		if err := db.Tx(ctx, func(ctx context.Context) error { return pub.Publish(ctx, staged) }); err != nil {
			t.Fatal(err)
		}
	}

	relay := box.Relay(&streamPublisher{next: nats.NewPublisher(link.js), ensure: func(ctx context.Context) error {
		return ensureStream(ctx, link.js, cfg)
	}}, outbox.RelayConfig{Interval: 50 * time.Millisecond, Logger: slog.New(slog.DiscardHandler)})
	if err := relay.Start(ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = relay.Shutdown(context.Background()) })

	got := make(chan event.Message[event.SessionData], 2)
	src, err := waitForSubscription(ctx, link.js, cfg)
	if err != nil {
		t.Fatal(err)
	}
	consumer := wardsdk.NewConsumer(src, wardsdk.Events{SessionEnded: func(_ context.Context, m event.Message[event.SessionData]) error {
		got <- m
		return nil
	}}, dove.ConsumerConfig{Logger: slog.New(slog.DiscardHandler)})
	if err := consumer.Start(ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = consumer.Shutdown(context.Background()) })

	select {
	case m := <-got:
		if m.ID != staged.ID || m.Type != event.SessionEnded || m.Data.SessionID != "s1" || !m.Timestamp.Equal(now) {
			t.Fatalf("got %+v", m)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("no event arrived")
	}
	select {
	case m := <-got:
		t.Fatalf("the event arrived twice: %+v", m)
	case <-time.After(500 * time.Millisecond):
	}
	info, err := link.js.Stream(ctx, cfg.Stream)
	if err != nil {
		t.Fatal(err)
	}
	if subjects := info.CachedInfo().Config.Subjects; len(subjects) != 1 || subjects[0] != cfg.SubjectPrefix+".>" {
		t.Fatalf("stream subjects %v", subjects)
	}
	msg, err := info.GetLastMsgForSubject(ctx, event.Subject(cfg.SubjectPrefix, event.SessionEnded))
	if err != nil {
		t.Fatal(err)
	}
	if msg.Header.Get(event.HeaderType) != string(event.SessionEnded) || msg.Header.Get(event.HeaderApp) != appID.String() {
		t.Fatalf("headers %v", msg.Header)
	}
	// Ensuring the stream again leaves it as it is.
	if err := ensureStream(ctx, link.js, cfg); err != nil {
		t.Fatal(err)
	}

	// A stream deleted while ward runs comes back with the next event.
	if err := link.js.DeleteStream(ctx, cfg.Stream); err != nil {
		t.Fatal(err)
	}
	staged.ID = uuid.NewV7().String()
	if err := db.Tx(ctx, func(ctx context.Context) error { return pub.Publish(ctx, staged) }); err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(15 * time.Second); ; time.Sleep(50 * time.Millisecond) {
		stream, err := link.js.Stream(ctx, cfg.Stream)
		if err == nil {
			msg, err = stream.GetLastMsgForSubject(ctx, event.Subject(cfg.SubjectPrefix, event.SessionEnded))
		}
		if err == nil && msg.Header.Get("Dove-Id") == staged.ID {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("the event did not reach a new stream: %v", err)
		}
	}
}

// waitForSubscription subscribes to every event once the relay has created
// the stream.
func waitForSubscription(ctx context.Context, js jetstream.JetStream, cfg NATSConfig) (*nats.Source, error) {
	deadline := time.Now().Add(10 * time.Second)
	for {
		src, err := nats.NewSubscription(nats.Config{JS: js, Stream: cfg.Stream}, nats.Subscription{Topic: wardsdk.Subjects(cfg.SubjectPrefix), Group: "test"})
		if err == nil || time.Now().After(deadline) {
			return src, err
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(100 * time.Millisecond):
		}
	}
}

func randomHex(t *testing.T) string {
	t.Helper()
	b := make([]byte, 4)
	if _, err := rand.Read(b); err != nil {
		t.Fatal(err)
	}
	return hex.EncodeToString(b)
}
