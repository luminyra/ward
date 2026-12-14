package webhook

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"net/http"
	"time"
	"uuid"

	"github.com/luminyra/cask"
	"github.com/luminyra/dove"
	"github.com/luminyra/hail"
	"github.com/luminyra/ward/internal/domain/app"
)

// Table is the table of the queue. hail keeps its leases in webhooks_leases.
const Table = "webhooks"

// timeout is how long an app's backend has to accept a webhook.
const timeout = 10 * time.Second

// Enqueuer stages events in the transaction of the context, as a
// *hail.Queue does when given no transaction of its own.
type Enqueuer interface {
	Enqueue(ctx context.Context, tx *sql.Tx, events ...hail.Event) error
}

// NewQueue keeps webhooks in db until they are sent. An event is staged in
// the transaction of the context, and only if its app has a webhook then.
func NewQueue(db *cask.DB) (*hail.Queue, error) {
	return hail.NewQueue(db.Pool(), hail.QueueConfig{Table: Table, TxOf: db.TxOf, Accept: hasWebhook})
}

// hasWebhook reports whether the app of e has a webhook, in the transaction
// that would stage e.
func hasWebhook(ctx context.Context, tx *sql.Tx, e hail.Event) (bool, error) {
	var ok bool
	err := tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM apps WHERE id = $1 AND webhook_url <> '')`, e.Tenant).Scan(&ok)
	return ok, err
}

// Publisher stages the messages of Users and Sessions as webhooks, so that
// dove's middleware, such as the tracing of oteldove.Publisher, wraps the
// staging. The app header of a message becomes the event's tenant, and its
// key, a user ID, the key that orders the user's webhooks. Its other headers,
// such as a trace context, are kept with the event and not sent.
type Publisher struct{ queue Enqueuer }

// NewPublisher stages in queue.
func NewPublisher(queue Enqueuer) Publisher { return Publisher{queue: queue} }

// Publish stages msgs in the transaction of ctx.
func (p Publisher) Publish(ctx context.Context, msgs ...dove.Message) error {
	events := make([]hail.Event, len(msgs))
	for i, m := range msgs {
		appID, err := uuid.Parse(m.Headers[appHeader])
		if err != nil {
			return fmt.Errorf("webhook: no app: %w", err)
		}
		headers := maps.Clone(m.Headers)
		delete(headers, appHeader)
		delete(headers, typeHeader)
		events[i] = hail.Event{ID: m.ID, Tenant: appID.String(), Key: m.Key, Type: m.Headers[typeHeader],
			Payload: m.Payload, Headers: headers}
	}
	return p.queue.Enqueue(ctx, nil, events...)
}

// Resolver finds the webhook of the app that is an event's tenant. An app
// that is gone or has no webhook has its events dropped.
func Resolver(apps app.Repository) hail.Resolver {
	return hail.ResolverFunc(func(ctx context.Context, tenant string) (hail.Endpoint, error) {
		appID, err := uuid.Parse(tenant)
		if err != nil {
			return hail.Endpoint{}, hail.ErrNoEndpoint
		}
		a, err := apps.Get(ctx, appID)
		if errors.Is(err, app.ErrNotFound) {
			return hail.Endpoint{}, hail.ErrNoEndpoint
		}
		if err != nil {
			return hail.Endpoint{}, err
		}
		hook := a.Webhook()
		if hook.URL == "" {
			return hail.Endpoint{}, hail.ErrNoEndpoint
		}
		endpoint := hail.Endpoint{URL: hook.URL}
		// ward makes every secret, so an unusable one is not expected. It
		// would leave the endpoint without one, which fails each attempt,
		// until the webhook is set again or the events grow too old.
		if key, err := hook.Key(); err == nil && len(key) > 0 {
			endpoint.Secrets = []hail.Secret{key}
		}
		return endpoint, nil
	})
}

// NewSender posts webhooks for ward: with User-Agent ward, allowing an
// app's backend 10 seconds, and following no redirect, since a redirect is
// no acceptance and following one would carry the signed user data wherever
// it points.
//
// Unlike hail's default client, it dials internal addresses. Only the
// operator, who holds the admin token, sets webhook URLs, and app.SetWebhook
// allows http to a private network, such as a backend in the same cluster,
// besides https anywhere; a guard against internal addresses would refuse
// the backends ward is meant to reach.
func NewSender() *hail.Sender {
	// Connections to a backend are kept for the next round, rather than
	// opened anew for most of it.
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.MaxIdleConnsPerHost = hail.DefaultInFlight
	client := &http.Client{
		Transport:     transport,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	return &hail.Sender{Client: client, Timeout: timeout, UserAgent: "ward"}
}

// NewDispatcher sends the webhooks of queue to the apps' backends, as
// README.md describes: hail's defaults, but for ward's sender and its 10
// seconds. Each delivery runs through middleware, the first outermost, and
// one that is accepted is logged at info.
func NewDispatcher(queue *hail.Queue, apps app.Repository, logger *slog.Logger, cfg hail.DispatcherConfig) (*hail.Dispatcher, error) {
	cfg.Timeout = timeout
	cfg.Send = NewSender().Send
	cfg.Logger = logger
	cfg.Middleware = append(cfg.Middleware, Delivered(logger))
	return hail.NewDispatcher(queue, Resolver(apps), cfg)
}

// Delivered logs each webhook its backend accepted, at info, with its app
// and ID but nothing of its content, which holds a user's address. It logs
// in the context of the delivery, which carries the trace of the request
// that caused the webhook when Traced runs before it.
func Delivered(logger *slog.Logger) hail.Middleware {
	return func(next hail.Handler) hail.Handler {
		return func(ctx context.Context, d hail.Delivery) error {
			if err := next(ctx, d); err != nil {
				return err
			}
			logger.InfoContext(ctx, "webhook delivered", slog.String("app.id", d.Event.Tenant),
				slog.String("message_id", d.Event.ID), slog.Int("attempt", d.Attempt))
			return nil
		}
	}
}

// Traced runs each delivery through m, a dove middleware such as
// oteldove.Middleware, which continues the trace kept in the event's
// headers.
func Traced(m dove.Middleware) hail.Middleware {
	return func(next hail.Handler) hail.Handler {
		return func(ctx context.Context, d hail.Delivery) error {
			h := m(func(ctx context.Context, _ dove.Message) error { return next(ctx, d) })
			return h(ctx, dove.Message{ID: d.Event.ID, Topic: Topic, Key: d.Event.Key, Headers: d.Event.Headers, Payload: d.Event.Payload})
		}
	}
}

// Purger drops the webhooks of a tenant, as a *hail.Queue does.
type Purger interface {
	Purge(ctx context.Context, tenant string) (int64, error)
}

// Apps is an app.Repository that drops the webhooks of an app it deletes,
// which the queue would otherwise keep until each had its turn.
type Apps struct {
	app.Repository
	queue Purger
}

// NewApps watches repo and purges queue.
func NewApps(repo app.Repository, queue Purger) *Apps { return &Apps{Repository: repo, queue: queue} }

// Delete removes the app, then its webhooks. Those a failed purge leaves,
// or a change committed meanwhile stages, are dropped when their turn comes,
// as their app has no webhook then.
func (r *Apps) Delete(ctx context.Context, id uuid.UUID, confirm func(*app.App) error) error {
	if err := r.Repository.Delete(ctx, id, confirm); err != nil {
		return err
	}
	_, _ = r.queue.Purge(ctx, id.String())
	return nil
}
