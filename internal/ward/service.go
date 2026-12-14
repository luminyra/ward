package ward

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"time"

	"github.com/luminyra/cask"
	"github.com/luminyra/dove/outbox"
	"github.com/luminyra/dove/smtp"
	"github.com/luminyra/ioc"
	"github.com/luminyra/obs/oteldove"
	"github.com/luminyra/obs/oteltrans"
	"github.com/luminyra/obs/telemetry"
	"github.com/luminyra/resil"
	"github.com/luminyra/seal"
	"github.com/luminyra/sl"
	"github.com/luminyra/srv"
	"github.com/luminyra/tick"
	"github.com/luminyra/trans/rest"
	"github.com/luminyra/ward/internal/adapter/appcache"
	"github.com/luminyra/ward/internal/adapter/mail"
	"github.com/luminyra/ward/internal/adapter/persistence"
	"github.com/luminyra/ward/internal/adapter/persistence/migrations"
	"github.com/luminyra/ward/internal/adapter/webhook"
	"github.com/luminyra/ward/internal/application/accounts"
	"github.com/luminyra/ward/internal/application/apps"
	"github.com/luminyra/ward/internal/application/sessions"
	"github.com/luminyra/ward/internal/port/gateway"
	"github.com/luminyra/ward/internal/port/rpc"
	"github.com/luminyra/ward/pkg/clock"
)

// Service is the assembled ward process. srv runs it: migrations first,
// then the mail relay, the webhook dispatcher, housekeeping and the server, with
// readiness tied to the database. The container closes the resources after Run returns.
type Service struct {
	lifecycle *srv.App
	server    *rest.Server
}

// Run serves until ctx ends, then shuts down gracefully.
func (s *Service) Run(ctx context.Context) error { return s.lifecycle.Run(ctx) }

// GRPCAddr returns the bound gRPC address once the service has started.
func (s *Service) GRPCAddr() net.Addr { return s.server.GRPCAddr() }

// HTTPAddr returns the bound HTTP address once the service has started.
func (s *Service) HTTPAddr() net.Addr { return s.server.HTTPAddr() }

func registerService(c *ioc.Container) {
	c.Provide(func(c *ioc.Container) (*Service, error) {
		logger, db := c.Need[*slog.Logger](), c.Need[*cask.DB]()
		lifecycle := srv.New(srv.Config{Logger: logger})
		server, err := newServer(c, lifecycle)
		if err != nil {
			return nil, err
		}
		relay, err := newRelay(c)
		if err != nil {
			return nil, err
		}
		webhooks := newWebhookDispatcher(c)
		lifecycle.Check("postgres", db.Ping)
		lifecycle.Add(
			srv.Hook("migrations", func(ctx context.Context) error { return db.Migrate(ctx, migrations.FS) }, nil),
			srv.Serve("mail-relay", relay),
			srv.Serve("webhooks", webhooks),
			srv.Serve("housekeeping", newHousekeeping(c, webhooks)),
			srv.Serve("server", server),
		)
		return &Service{lifecycle: lifecycle, server: server}, nil
	})
}

// newServer serves ward's RPCs over gRPC and HTTP/JSON. Browsers reach the
// gateway through the apps' cross-origin policy, with refresh tokens in
// cookies. Behind trusted proxies, the client is the address they report.
// Requests are logged at Info, and at Error only when ward fails: a 4xx is
// ward refusing a bad request, not a warning.
func newServer(c *ioc.Container, lifecycle *srv.App) (*rest.Server, error) {
	cfg, logger := c.Need[Config](), c.Need[*slog.Logger]()
	// The lookups that identify callers and check origins are cached.
	directory := apps.Directory{Reads: c.Need[*appcache.ReadModel]()}
	cors := gateway.CORS(directory, logger)
	users, err := rpc.RememberRejections(c.Need[*sessions.Service](), cfg.AuthCache.Capacity)
	if err != nil {
		return nil, err
	}
	messages, err := rpc.Translations()
	if err != nil {
		return nil, err
	}
	server := rest.NewServer(rest.ServerOptions{
		Translator: messages,
		GRPCAddr:   cfg.GRPC.Addr, HTTPAddr: cfg.HTTP.Addr, Logger: logger,
		Middleware: rpc.Middleware(rpc.NewAuth(directory, users, cfg.AdminToken), c.Need[limits]().client, logger, messages),
		// The cross-origin policy is the apps' own, enforced by cors.
		Gateway: rest.Options{
			ForwardHeaders:   []string{rpc.AppHeader, rpc.ClientIPHeader, rpc.ClientUserAgentHeader, rpc.UserAgentHeader},
			AllowCrossOrigin: true,
		},
		WrapGateway:     func(h http.Handler) http.Handler { return cors(gateway.SessionCookies(gateway.UserAgent(h))) },
		Handlers:        map[string]http.Handler{"GET /.well-known/jwks.json": c.Need[*seal.KeyRing]().Handler(5 * time.Minute)},
		Ready:           lifecycle.ReadyHandler(),
		HTTPMiddleware:  []func(http.Handler) http.Handler{sl.HTTPMiddleware(logger, sl.HTTPConfig{Level: sl.ServerErrorLevel})},
		Instrumentation: oteltrans.Instrumentation(c.Need[*telemetry.Instruments]()),
		TrustedProxies:  cfg.HTTP.TrustedProxies,
	})
	account, signIns, operator := c.Need[*accounts.Service](), c.Need[*sessions.Service](), c.Need[*accounts.Operator]()
	return server, rpc.RegisterServices(server.Gateway(), rpc.Servers{
		User:      rpc.NewUserServer(account, operator, signIns),
		Account:   rpc.NewAccountServer(account, signIns),
		Session:   rpc.NewSessionServer(signIns),
		App:       rpc.NewAppServer(c.Need[*apps.Manager]()),
		UserAdmin: rpc.NewUserAdminServer(operator),
	})
}

// limits are the rate limiters: of each client address, which each instance
// counts on its own, and of each account for sign-in and for mail, which
// the database counts for all of them.
type limits struct {
	client      rpc.Limiter
	login, mail rpc.AccountLimit
}

// newLimits builds the rate limiters the configuration describes.
func newLimits(cfg RateLimitConfig, db *cask.DB) (limits, error) {
	var errs []error
	shared := func(name string, c resil.LimiterConfig) rpc.Counter {
		l, err := persistence.NewRateLimit(db, name, c)
		errs = append(errs, err)
		return l
	}
	client, err := resil.NewKeyedLimiter(cfg.ClientIP, cfg.MaxKeys)
	errs = append(errs, err)
	built := limits{
		client: client,
		login: rpc.AccountLimit{
			PerSource:  shared("login/source", cfg.Login.PerSource),
			PerAccount: shared("login/account", cfg.Login.PerAccount),
		},
		mail: rpc.AccountLimit{
			PerSource:  shared("mail/source", cfg.Mail.PerSource),
			PerAccount: shared("mail/account", cfg.Mail.PerAccount),
		},
	}
	if err := errors.Join(errs...); err != nil {
		return limits{}, err
	}
	return built, nil
}

// newRelay sends committed mail.
func newRelay(c *ioc.Container) (*outbox.Relay, error) {
	cfg, logger := c.Need[Config](), c.Need[*slog.Logger]()
	sender, err := smtp.New(cfg.SMTP, logger, oteldove.Middleware(c.Need[*telemetry.Instruments]()))
	if err != nil {
		return nil, err
	}
	return c.Need[*outbox.Outbox]().Relay(sender, relayConfig(logger)), nil
}

// relayConfig keeps no mail once the relay is done with it, since its links
// carry live tokens: a mail's row is deleted as soon as it is sent. Mail
// that can never be sent, such as one the server refuses with a 5xx reply
// to RCPT TO or DATA, goes to mail.DeadLetters, which logs it without its
// recipient or content, and its row is deleted too. Failures that may pass,
// such as an unreachable server, are retried without limit.
func relayConfig(logger *slog.Logger) outbox.RelayConfig {
	return outbox.RelayConfig{Interval: time.Second, Retention: -1, DeadLetter: mail.DeadLetters(logger), Logger: logger}
}

// newWebhookDispatcher posts committed webhooks to apps' backends.
func newWebhookDispatcher(c *ioc.Container) *webhook.Dispatcher {
	logger := c.Need[*slog.Logger]()
	sender := webhook.NewSender(c.Need[*persistence.AppRepository](), c.Need[clock.Clock](), logger,
		oteldove.Middleware(c.Need[*telemetry.Instruments]()))
	return webhook.NewDispatcher(c.Need[*webhook.Queue](), sender, logger, webhook.DispatcherConfig{})
}

// expiredBatch is how many expired sessions housekeeping ends in one
// transaction.
const expiredBatch = 500

// newHousekeeping ends the sessions whose refresh token expired, telling
// apps of each, and deletes expired sessions, one-time tokens and rate limit
// counts, security events past their retention and webhooks long past theirs,
// hourly.
func newHousekeeping(c *ioc.Container, webhooks *webhook.Dispatcher) *tick.Scheduler {
	sessions, tokens := c.Need[*persistence.SessionRepository](), c.Need[*persistence.LinkTokenRepository]()
	ending := c.Need[*webhook.Sessions]()
	clk, db := c.Need[clock.Clock](), c.Need[*cask.DB]()
	events, retention := c.Need[*persistence.EventRepository](), c.Need[Config]().Events.Retention
	s := &tick.Scheduler{Logger: c.Need[*slog.Logger]()}
	s.Add(tick.Job{
		Name: "delete-expired", Schedule: tick.Every(time.Hour), Timeout: time.Minute,
		Run: func(ctx context.Context) error {
			if err := endExpired(ctx, ending, clk.Now()); err != nil {
				return err
			}
			_, sessionErr := sessions.DeleteExpired(ctx, clk.Now())
			_, tokenErr := tokens.DeleteExpired(ctx, clk.Now())
			_, limitErr := persistence.DeleteExpiredRateLimits(ctx, db)
			_, eventErr := events.DeleteBefore(ctx, clk.Now().Add(-retention))
			return errors.Join(sessionErr, tokenErr, limitErr, eventErr, webhooks.Sweep(ctx))
		},
	})
	return s
}

// endExpired ends every session whose refresh token expired before now, a
// batch at a time.
func endExpired(ctx context.Context, sessions *webhook.Sessions, now time.Time) error {
	for {
		ended, err := sessions.EndExpired(ctx, now, expiredBatch)
		if err != nil || len(ended) < expiredBatch {
			return err
		}
	}
}
