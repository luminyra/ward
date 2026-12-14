package ward

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"sync"
	"time"

	"github.com/luminyra/cask"
	"github.com/luminyra/dove/outbox"
	"github.com/luminyra/dove/smtp"
	"github.com/luminyra/glot"
	"github.com/luminyra/hail"
	"github.com/luminyra/ioc"
	"github.com/luminyra/obs/oteldove"
	"github.com/luminyra/obs/otelmemo"
	"github.com/luminyra/obs/oteltrans"
	"github.com/luminyra/obs/telemetry"
	"github.com/luminyra/sl"
	"github.com/luminyra/srv"
	"github.com/luminyra/tick"
	"github.com/luminyra/trans/rest"
	"github.com/luminyra/trans/rpc/mw"
	"github.com/luminyra/ward/internal/adapter/appcache"
	"github.com/luminyra/ward/internal/adapter/jwt"
	"github.com/luminyra/ward/internal/adapter/mail"
	"github.com/luminyra/ward/internal/adapter/persistence"
	"github.com/luminyra/ward/internal/adapter/persistence/migrations"
	"github.com/luminyra/ward/internal/adapter/sms"
	"github.com/luminyra/ward/internal/adapter/webhook"
	"github.com/luminyra/ward/internal/application/access"
	"github.com/luminyra/ward/internal/application/accounts"
	"github.com/luminyra/ward/internal/application/apps"
	"github.com/luminyra/ward/internal/application/federation"
	"github.com/luminyra/ward/internal/application/sessions"
	"github.com/luminyra/ward/internal/port/gateway"
	"github.com/luminyra/ward/internal/port/oidc"
	"github.com/luminyra/ward/internal/port/rpc"
	"github.com/luminyra/ward/pkg/clock"
)

// Service is the assembled ward process. srv runs it: migrations first,
// then the mail relay, the webhook dispatcher, housekeeping and the server, with
// readiness tied to the database. The internal listener starts before them all
// and stops after. The container closes the resources after Run returns.
type Service struct {
	lifecycle *srv.App
	server    *rest.Server
	internal  *srv.HTTPServer // nil when disabled
}

// Run serves until ctx ends, then shuts down gracefully.
func (s *Service) Run(ctx context.Context) error { return s.lifecycle.Run(ctx) }

// GRPCAddr returns the bound gRPC address once the service has started.
func (s *Service) GRPCAddr() net.Addr { return s.server.GRPCAddr() }

// HTTPAddr returns the bound HTTP address once the service has started.
func (s *Service) HTTPAddr() net.Addr { return s.server.HTTPAddr() }

// InternalAddr returns the bound address of the internal listener once the
// service has started, and nil when it is disabled.
func (s *Service) InternalAddr() net.Addr {
	if s.internal == nil {
		return nil
	}
	return s.internal.Addr()
}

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
		webhooks, err := newWebhookDispatcher(c)
		if err != nil {
			return nil, err
		}
		texts, err := newTextDispatcher(c)
		if err != nil {
			return nil, err
		}
		lifecycle.Check("postgres", db.Ping)
		service := &Service{lifecycle: lifecycle, server: server}
		if cfg := c.Need[Config]().Internal; !cfg.Disabled {
			// First, so that ward answers /livez while it migrates.
			service.internal = lifecycle.InternalServer(cfg.Addr, map[string]http.Handler{
				"GET /metrics": c.Need[*telemetry.Instruments]().PrometheusHandler(),
			})
			lifecycle.Add(srv.Serve("internal", service.internal))
		}
		lifecycle.Add(
			srv.Hook("migrations", func(ctx context.Context) error { return db.Migrate(ctx, migrations.FS) }, nil),
			srv.Serve("mail-relay", relay),
			srv.Serve("webhooks", webhooks),
			srv.Serve("text-messages", texts),
			srv.Serve("housekeeping", newHousekeeping(c, webhooks, texts)),
			srv.Serve("server", server),
		)
		return service, nil
	})
}

// newServer serves ward's RPCs over gRPC and HTTP/JSON. Browsers reach the
// gateway through the apps' cross-origin policy, with refresh tokens in
// cookies. Behind trusted proxies, the client is the address they report.
// Requests are logged at Info, and at Error only when ward fails: a 4xx is
// ward refusing a bad request, not a warning. Without the access log, only
// the requests that warn or fail are.
func newServer(c *ioc.Container, lifecycle *srv.App) (*rest.Server, error) {
	cfg, logger := c.Need[Config](), c.Need[*slog.Logger]()
	maskHints()
	// The lookups that identify callers and check origins are cached.
	directory := apps.Directory{Reads: c.Need[*appcache.ReadModel]()}
	cors := gateway.CORS(directory, logger)
	users, err := rpc.RememberRejections(c.Need[*sessions.Service](), cfg.AuthCache.Capacity)
	if err != nil {
		return nil, err
	}
	if _, err := otelmemo.Observe(c.Need[*telemetry.Instruments](), "rejected_tokens", users); err != nil {
		return nil, err
	}
	messages, err := rpc.Translations()
	if err != nil {
		return nil, err
	}
	handlers, err := newProvider(c, directory, messages)
	if err != nil {
		return nil, err
	}
	// The keys of access tokens alone; see jwt.Keys.
	handlers["GET /.well-known/jwks.json"] = c.Need[jwt.Keys]().Access.Handler(5 * time.Minute)
	server := rest.NewServer(rest.ServerOptions{
		Translator: messages,
		GRPCAddr:   cfg.GRPC.Addr, HTTPAddr: cfg.HTTP.Addr, Logger: logger,
		Middleware: rpc.Middleware(rpc.NewAuth(directory, users, cfg.AdminToken), c.Need[limits]().client, logger, mw.LogConfig{Quiet: !cfg.AccessLog}, messages),
		// The cross-origin policy is the apps' own, enforced by cors.
		Gateway: rest.Options{
			ForwardHeaders:   []string{rpc.AppHeader, rpc.ClientIPHeader, rpc.ClientUserAgentHeader, rpc.UserAgentHeader},
			AllowCrossOrigin: true,
		},
		WrapGateway:     func(h http.Handler) http.Handler { return cors(gateway.SessionCookies(gateway.UserAgent(h))) },
		Handlers:        handlers,
		Ready:           lifecycle.ReadyHandler(),
		HTTPMiddleware:  []func(http.Handler) http.Handler{sl.HTTPMiddleware(logger, sl.HTTPConfig{Level: sl.ServerErrorLevel, Quiet: !cfg.AccessLog})},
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
		Access:    rpc.NewAccessServer(c.Need[*access.Service]()),
	})
}

// maskHints keeps the OpenID parameters that name a user out of the request
// log, whose middleware reads sl.SecretKeys as it is made.
var maskHints = sync.OnceFunc(func() { sl.SecretKeys = append(sl.SecretKeys, "id_token_hint", "login_hint") })

// newProvider returns the routes that make ward an OpenID Provider: its
// authorization endpoints and login page.
func newProvider(c *ioc.Container, directory apps.Directory, messages *glot.Bundle) (map[string]http.Handler, error) {
	cfg, keys, clk := c.Need[Config](), c.Need[jwt.Keys](), c.Need[clock.Clock]()
	published, err := keys.PublicSet()
	if err != nil {
		return nil, err
	}
	provider, err := oidc.New(oidc.Config{
		Issuer: cfg.Issuer, Apps: directory, SignIns: c.Need[*sessions.Service](),
		Accounts:   c.Need[*accounts.Service](),
		Federation: c.Need[*federation.Service](),
		Hints:      jwt.NewVerifier(cfg.Issuer, keys, clk), PublicKeys: published, Lifetime: cfg.Tokens.SessionTTL,
		Messages: messages, Clients: c.Need[limits]().client, Clock: clk, Logger: c.Need[*slog.Logger](),
	})
	if err != nil {
		return nil, err
	}
	return provider.Handlers(), nil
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

// newWebhookDispatcher posts committed webhooks to apps' backends, each in
// the trace of the request that caused it.
func newWebhookDispatcher(c *ioc.Container) (*hail.Dispatcher, error) {
	return webhook.NewDispatcher(c.Need[*hail.Queue](), c.Need[*persistence.AppRepository](), c.Need[*slog.Logger](),
		hail.DispatcherConfig{Middleware: []hail.Middleware{webhook.Traced(oteldove.Middleware(c.Need[*telemetry.Instruments]()))}})
}

// newTextDispatcher hands committed text messages to the SMS endpoint. With
// none configured, nothing is queued for it.
func newTextDispatcher(c *ioc.Container) (*hail.Dispatcher, error) {
	endpoint, err := c.Need[Config]().SMS.endpoint()
	if err != nil {
		return nil, err
	}
	return sms.NewDispatcher(c.Need[textQueue]().Queue, endpoint, c.Need[*slog.Logger](),
		hail.DispatcherConfig{Middleware: []hail.Middleware{webhook.Traced(oteldove.Middleware(c.Need[*telemetry.Instruments]()))}})
}

// expiredBatch is how many expired sessions housekeeping ends in one
// transaction.
const expiredBatch = 500

// newHousekeeping ends the sessions whose refresh token expired, telling
// apps of each, and deletes expired sessions, one-time tokens and codes,
// waiting sign-ins, passkey challenges, authorization codes, sign-ins with providers and rate limit counts, security events past their retention and webhooks and
// text messages long past theirs, hourly.
func newHousekeeping(c *ioc.Container, webhooks, texts *hail.Dispatcher) *tick.Scheduler {
	sessions, tokens := c.Need[*persistence.SessionRepository](), c.Need[*persistence.LinkTokenRepository]()
	ending := c.Need[*webhook.Sessions]()
	clk, counters := c.Need[clock.Clock](), c.Need[rateCounters]()
	events, retention := c.Need[*persistence.EventRepository](), c.Need[Config]().Events.Retention
	challenges := c.Need[*persistence.ChallengeRepository]()
	pending := c.Need[*persistence.PendingRepository]()
	passkeys := c.Need[*persistence.PasskeyChallengeRepository]()
	codes := c.Need[*persistence.CodeRepository]()
	flows := c.Need[*persistence.FlowRepository]()
	s := &tick.Scheduler{Logger: c.Need[*slog.Logger]()}
	s.Add(tick.Job{
		Name: "delete-expired", Schedule: tick.Every(time.Hour), Timeout: time.Minute,
		Run: func(ctx context.Context) error {
			if err := endExpired(ctx, ending, clk.Now()); err != nil {
				return err
			}
			_, sessionErr := sessions.DeleteExpired(ctx, clk.Now())
			_, tokenErr := tokens.DeleteExpired(ctx, clk.Now())
			_, limitErr := counters.DeleteExpired(ctx)
			_, eventErr := events.DeleteBefore(ctx, clk.Now().Add(-retention))
			_, codeErr := challenges.DeleteExpired(ctx, clk.Now())
			_, pendingErr := pending.DeleteExpired(ctx, clk.Now())
			_, passkeyErr := passkeys.DeleteExpired(ctx, clk.Now())
			_, grantErr := codes.DeleteExpired(ctx, clk.Now())
			_, flowErr := flows.DeleteExpired(ctx, clk.Now())
			return errors.Join(sessionErr, tokenErr, limitErr, eventErr, codeErr, pendingErr, passkeyErr, grantErr, flowErr,
				webhooks.Sweep(ctx), texts.Sweep(ctx))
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
