package webhook

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"net/http"
	"slices"
	"strings"
	"sync/atomic"
	"time"
	"uuid"

	"github.com/luminyra/cask"
	"github.com/luminyra/dove"
	"github.com/luminyra/hail"
	"github.com/luminyra/ward/event"
	"github.com/luminyra/ward/internal/domain/app"
	"github.com/luminyra/ward/pkg/clock"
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
// the transaction of the context, once for each webhook that takes it: each
// webhook is a tenant of the queue, so that a slow one holds up no other.
func NewQueue(db *cask.DB) (*hail.Queue, error) {
	return hail.NewQueue(db.Pool(), hail.QueueConfig{Table: Table, TxOf: db.TxOf})
}

// Static is a webhook of the configuration file, rather than of an app.
type Static struct {
	// Name names it in the logs, and in the queue as the tenant
	// "config:<name>".
	Name string
	URL  string
	// Secrets each sign every webhook.
	Secrets []hail.Secret
	// Apps are the apps whose events it takes; none takes every app's.
	Apps []uuid.UUID
	// EventTypes are the types it takes; none takes every type.
	EventTypes []string
	Disabled   bool
}

// staticPrefix starts the tenant of a webhook of the configuration file. An
// app's webhook is a tenant named by its ID.
const staticPrefix = "config:"

func (s Static) takes(appID uuid.UUID, t event.Type) bool {
	return !s.Disabled && t.MatchesAny(s.EventTypes) && (len(s.Apps) == 0 || slices.Contains(s.Apps, appID))
}

// Store finds the apps' webhooks, as a *persistence.WebhookRepository does.
// List reads in the transaction of the context, when it carries one.
type Store interface {
	ByID(ctx context.Context, id uuid.UUID) (*app.Webhook, error)
	List(ctx context.Context, appID uuid.UUID) ([]*app.Webhook, error)
}

// Webhooks finds the webhooks that events go to: the apps' own, from the
// Store, and those of the configuration file, which SetStatic replaces
// while ward runs. It is safe for concurrent use.
type Webhooks struct {
	store  Store
	clock  clock.Clock
	static atomic.Pointer[[]Static]
}

// NewWebhooks finds the apps' webhooks in store, signed with the secrets
// that are valid at the clock's time.
func NewWebhooks(store Store, clk clock.Clock) *Webhooks {
	w := &Webhooks{store: store, clock: clk}
	w.static.Store(&[]Static{})
	return w
}

// SetStatic replaces the webhooks of the configuration file. Events already
// queued for one that is gone are dropped when their turn comes.
func (w *Webhooks) SetStatic(static []Static) { w.static.Store(&static) }

// Tenants returns the tenants of the webhooks that take events of type t
// about the app, its own read in the transaction of the context.
func (w *Webhooks) Tenants(ctx context.Context, appID uuid.UUID, t event.Type) ([]string, error) {
	own, err := w.store.List(ctx, appID)
	if err != nil {
		return nil, err
	}
	var tenants []string
	for _, hook := range own {
		if hook.Takes(t) {
			tenants = append(tenants, hook.ID().String())
		}
	}
	for _, s := range *w.static.Load() {
		if s.takes(appID, t) {
			tenants = append(tenants, staticPrefix+s.Name)
		}
	}
	return tenants, nil
}

// Resolve returns the endpoint of a tenant: its URL, the secrets that sign
// for it now and the types it takes. One that is gone or disabled has no
// endpoint, so hail drops its events.
func (w *Webhooks) Resolve(ctx context.Context, tenant string) (hail.Endpoint, error) {
	if name, ok := strings.CutPrefix(tenant, staticPrefix); ok {
		for _, s := range *w.static.Load() {
			if s.Name == name && !s.Disabled {
				return hail.Endpoint{URL: s.URL, Secrets: s.Secrets, Types: s.EventTypes}, nil
			}
		}
		return hail.Endpoint{}, hail.ErrNoEndpoint
	}
	id, err := uuid.Parse(tenant)
	if err != nil {
		return hail.Endpoint{}, hail.ErrNoEndpoint
	}
	hook, err := w.store.ByID(ctx, id)
	if errors.Is(err, app.ErrWebhookNotFound) {
		return hail.Endpoint{}, hail.ErrNoEndpoint
	}
	if err != nil {
		return hail.Endpoint{}, err
	}
	if hook.Disabled() {
		return hail.Endpoint{}, hail.ErrNoEndpoint
	}
	endpoint := hail.Endpoint{URL: hook.URL(), Types: hook.EventTypes()}
	// ward makes every secret, so an unusable one is not expected. It would
	// leave the endpoint without one, which fails each attempt, until the
	// secret is rotated or the events grow too old.
	for _, text := range hook.Secrets(w.clock.Now()) {
		if secret, err := hail.ParseSecret(text); err == nil {
			endpoint.Secrets = append(endpoint.Secrets, secret)
		}
	}
	return endpoint, nil
}

// Publisher stages the messages of Users, Sessions and Pushes as events, so
// that dove's middleware, such as the tracing of oteldove.Publisher, wraps
// the staging. Each message becomes a webhook for each of its app's webhooks
// that takes its type, ordered by its key, a user ID, and, with NATS, a
// message on the subject of its type. Every copy has the message's ID, the
// event's ID, which it is given when it has none. The app and type headers of
// a message are read; its other headers, such as a trace context, are kept
// with the webhooks and not sent, and are sent with the NATS message.
type Publisher struct {
	queue    Enqueuer
	webhooks *Webhooks
	nats     dove.Publisher
	prefix   string
}

// NewPublisher stages webhooks in queue, for the webhooks that w finds.
func NewPublisher(queue Enqueuer, w *Webhooks) Publisher {
	return Publisher{queue: queue, webhooks: w}
}

// WithNATS returns a publisher that also stages each event in nats, such as
// the TxPublisher of an outbox whose relay publishes to NATS, on the
// subject event.Subject(prefix, type).
func (p Publisher) WithNATS(nats dove.Publisher, prefix string) Publisher {
	p.nats, p.prefix = nats, prefix
	return p
}

// Publish stages msgs in the transaction of ctx.
func (p Publisher) Publish(ctx context.Context, msgs ...dove.Message) error {
	var hooks []hail.Event
	var out []dove.Message
	for _, m := range msgs {
		appID, err := uuid.Parse(m.Headers[appHeader])
		if err != nil {
			return fmt.Errorf("webhook: no app: %w", err)
		}
		kind := event.Type(m.Headers[typeHeader])
		if m.ID == "" {
			m.ID = uuid.NewV7().String()
		}
		headers := maps.Clone(m.Headers)
		delete(headers, appHeader)
		delete(headers, typeHeader)
		tenants, err := p.webhooks.Tenants(ctx, appID, kind)
		if err != nil {
			return err
		}
		for _, tenant := range tenants {
			hooks = append(hooks, hail.Event{ID: m.ID, Tenant: tenant, Key: m.Key, Type: string(kind), Payload: m.Payload, Headers: headers})
		}
		if p.nats != nil {
			published := maps.Clone(headers)
			if published == nil {
				published = map[string]string{}
			}
			published[event.HeaderType], published[event.HeaderApp] = string(kind), appID.String()
			out = append(out, dove.Message{ID: m.ID, Topic: event.Subject(p.prefix, kind), Key: m.Key, Payload: m.Payload, Headers: published, Time: m.Time})
		}
	}
	if len(hooks) > 0 {
		if err := p.queue.Enqueue(ctx, nil, hooks...); err != nil {
			return err
		}
	}
	if len(out) > 0 {
		return p.nats.Publish(ctx, out...)
	}
	return nil
}

// NewSender posts webhooks for ward: with User-Agent ward, allowing an
// app's backend 10 seconds, and following no redirect, since a redirect is
// no acceptance and following one would carry the signed user data wherever
// it points.
//
// Unlike hail's default client, it dials internal addresses. Only the
// operator, who holds the admin token, sets webhook URLs, and
// app.IsEndpointURL allows http to a private network, such as a backend in the same cluster,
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
func NewDispatcher(queue *hail.Queue, webhooks *Webhooks, logger *slog.Logger, cfg hail.DispatcherConfig) (*hail.Dispatcher, error) {
	cfg.Timeout = timeout
	cfg.Send = NewSender().Send
	cfg.Logger = logger
	cfg.Middleware = append(cfg.Middleware, Delivered(logger))
	return hail.NewDispatcher(queue, webhooks, cfg)
}

// Delivered logs each webhook its backend accepted, at info, with its
// webhook, as its tenant names it, and its ID but nothing of its content, which holds a user's address. It logs
// in the context of the delivery, which carries the trace of the request
// that caused the webhook when Traced runs before it.
func Delivered(logger *slog.Logger) hail.Middleware {
	return func(next hail.Handler) hail.Handler {
		return func(ctx context.Context, d hail.Delivery) error {
			if err := next(ctx, d); err != nil {
				return err
			}
			logger.InfoContext(ctx, "webhook delivered", slog.String("webhook", d.Event.Tenant),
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

// Apps is an app.Repository that drops what is queued for the webhooks of
// an app it deletes, which the queue would otherwise keep until each had its
// turn.
type Apps struct {
	app.Repository
	webhooks Store
	queue    Purger
}

// NewApps watches repo, whose apps' webhooks webhooks finds, and purges
// queue.
func NewApps(repo app.Repository, webhooks Store, queue Purger) *Apps {
	return &Apps{Repository: repo, webhooks: webhooks, queue: queue}
}

// Delete removes the app, with its webhooks, then what was queued for them.
// What a failed purge leaves, or a change committed meanwhile stages, is
// dropped when its turn comes, as the webhook is gone then.
func (r *Apps) Delete(ctx context.Context, id uuid.UUID, confirm func(*app.App) error) error {
	hooks, err := r.webhooks.List(ctx, id)
	if err != nil {
		return err
	}
	if err := r.Repository.Delete(ctx, id, confirm); err != nil {
		return err
	}
	for _, hook := range hooks {
		purge(ctx, r.queue, hook.ID())
	}
	return nil
}

// Repository is an app.WebhookRepository that drops what is queued for a
// webhook it deletes.
type Repository struct {
	app.WebhookRepository
	queue Purger
}

// NewRepository watches repo and purges queue.
func NewRepository(repo app.WebhookRepository, queue Purger) *Repository {
	return &Repository{WebhookRepository: repo, queue: queue}
}

// Delete removes the webhook, then what was queued for it.
func (r *Repository) Delete(ctx context.Context, appID, id uuid.UUID) error {
	if err := r.WebhookRepository.Delete(ctx, appID, id); err != nil {
		return err
	}
	purge(ctx, r.queue, id)
	return nil
}

func purge(ctx context.Context, q Purger, id uuid.UUID) {
	if _, err := q.Purge(ctx, id.String()); err != nil {
		slog.WarnContext(ctx, "failed to purge deleted webhook", "webhook_id", id.String(), "error", err)
	}
}
