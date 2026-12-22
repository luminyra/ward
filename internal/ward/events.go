package ward

import (
	"context"
	"errors"
	"log/slog"
	"sync/atomic"
	"time"

	"github.com/luminyra/cask"
	"github.com/luminyra/dove"
	"github.com/luminyra/dove/nats"
	"github.com/luminyra/dove/outbox"
	"github.com/luminyra/ioc"
	"github.com/luminyra/ward/internal/adapter/persistence"
	"github.com/luminyra/ward/internal/adapter/webhook"
	"github.com/luminyra/ward/pkg/clock"
	natsgo "github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"
)

// eventOutbox stages the events bound for NATS in the transaction of the
// change they report, in a table of their own, apart from mail.
type eventOutbox struct{ *outbox.Outbox }

// natsLink is the connection to NATS, when nats.url is set.
type natsLink struct {
	conn *natsgo.Conn
	js   jetstream.JetStream
}

// Close closes the connection. The relay settles a message only once
// JetStream acknowledged it, so nothing is lost that was not flushed.
func (l natsLink) Close() error {
	l.conn.Close()
	return nil
}

func registerEvents(c *ioc.Container) {
	repository(c, persistence.NewWebhookRepository)
	// The webhooks of apps come from the database, those of the operator
	// from the configuration, which Service.Watch keeps up to date.
	c.Provide(func(c *ioc.Container) (*webhook.Webhooks, error) {
		hooks := webhook.NewWebhooks(c.Need[*persistence.WebhookRepository](), c.Need[clock.Clock]())
		static, err := c.Need[Config]().staticWebhooks()
		if err != nil {
			return nil, err
		}
		hooks.SetStatic(static)
		return hooks, nil
	})
	c.Provide(func(c *ioc.Container) (eventOutbox, error) {
		box, err := outbox.New(c.Need[*cask.DB]().Pool(), outbox.Config{Table: eventTable, Dialect: outbox.Postgres})
		return eventOutbox{box}, err
	})
	c.Provide(func(c *ioc.Container) (natsLink, error) {
		cfg := c.Need[Config]().NATS
		logger := c.Need[*slog.Logger]()
		conn, err := nats.Connect(nats.Connection{URL: cfg.URL, CredsFile: cfg.CredsFile}, nats.ConnectOptions{Name: "ward", Logger: logger, Retry: true})
		if err != nil {
			return natsLink{}, err
		}
		js, err := jetstream.New(conn)
		if err != nil {
			conn.Close()
			return natsLink{}, err
		}
		return natsLink{conn: conn, js: js}, nil
	})
}

// eventTable is the outbox table of the events bound for NATS, which
// migration 0024 creates.
const eventTable = "event_outbox"

// newEventRelay publishes the committed events to NATS, each with its event
// ID as its message ID, which JetStream deduplicates on, so that an event
// the relay publishes twice, after a crash, is kept once. It returns nil
// without nats.url.
func newEventRelay(c *ioc.Container) *outbox.Relay {
	cfg := c.Need[Config]().NATS
	if cfg.URL == "" {
		return nil
	}
	link := c.Need[natsLink]()
	pub := &streamPublisher{next: nats.NewPublisher(link.js), ensure: func(ctx context.Context) error {
		return ensureStream(ctx, link.js, cfg)
	}}
	box := c.Need[eventOutbox]().Outbox
	return box.Relay(pub, outbox.RelayConfig{Interval: time.Second, Claimer: box.Claimer(), Logger: c.Need[baseLogger]().Logger})
}

// streamPublisher makes sure that the stream exists before it publishes the
// first message, and tries again on the next publication when it could not. A
// publication that finds no stream, as when it was deleted, makes the next one
// make sure again; other failures, such as a lost connection, do not.
type streamPublisher struct {
	next   dove.Publisher
	ensure func(context.Context) error

	ready atomic.Bool
}

// Publish publishes msgs once the stream exists. ensure runs without a lock:
// publications that find the stream unchecked at once each check it, which is
// harmless.
func (p *streamPublisher) Publish(ctx context.Context, msgs ...dove.Message) error {
	if !p.ready.Load() {
		if err := p.ensure(ctx); err != nil {
			return err
		}
		p.ready.Store(true)
	}
	err := p.next.Publish(ctx, msgs...)
	if errors.Is(err, jetstream.ErrNoStreamResponse) || errors.Is(err, natsgo.ErrNoResponders) {
		p.ready.Store(false)
	}
	return err
}

// System returns "nats", for the telemetry of the relay.
func (p *streamPublisher) System() string { return "nats" }

// ensureStream creates the stream of the events when there is none, over
// every subject under the prefix, kept for MaxAge. An existing stream is
// left as its owner configured it.
func ensureStream(ctx context.Context, js jetstream.JetStream, cfg NATSConfig) error {
	_, err := js.Stream(ctx, cfg.Stream)
	if !errors.Is(err, jetstream.ErrStreamNotFound) {
		return err
	}
	_, err = js.CreateStream(ctx, jetstream.StreamConfig{
		Name:        cfg.Stream,
		Description: "ward's events, as its webhooks carry them",
		Subjects:    []string{cfg.SubjectPrefix + ".>"},
		MaxAge:      cfg.MaxAge,
		Storage:     jetstream.FileStorage,
		Duplicates:  2 * time.Minute,
	})
	if errors.Is(err, jetstream.ErrStreamNameAlreadyInUse) {
		return nil
	}
	return err
}
