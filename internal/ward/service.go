package ward

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"time"

	"github.com/luminyra/cask"
	"github.com/luminyra/conf"
	"github.com/luminyra/disc"
	discovery "github.com/luminyra/disc/consul"
	"github.com/luminyra/dove/outbox"
	"github.com/luminyra/dove/smtp"
	"github.com/luminyra/glot"
	"github.com/luminyra/hail"
	"github.com/luminyra/ioc"
	"github.com/luminyra/obs/oteldove"
	"github.com/luminyra/obs/otelhail"
	"github.com/luminyra/obs/otelmemo"
	"github.com/luminyra/obs/otelresil"
	"github.com/luminyra/obs/oteltick"
	"github.com/luminyra/obs/oteltrans"
	"github.com/luminyra/obs/telemetry"
	"github.com/luminyra/seal"
	"github.com/luminyra/seal/workload"
	"github.com/luminyra/sl"
	"github.com/luminyra/srv"
	"github.com/luminyra/tick"
	"github.com/luminyra/trans/rest"
	"github.com/luminyra/trans/rpc/mw"
	"github.com/luminyra/ward/authz"
	"github.com/luminyra/ward/internal/adapter/appcache"
	"github.com/luminyra/ward/internal/adapter/changes"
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
	"github.com/luminyra/ward/internal/application/machines"
	"github.com/luminyra/ward/internal/application/sessions"
	"github.com/luminyra/ward/internal/domain/session"
	"github.com/luminyra/ward/internal/port/gateway"
	"github.com/luminyra/ward/internal/port/oidc"
	"github.com/luminyra/ward/internal/port/rpc"
	"github.com/luminyra/ward/pkg/clock"
	sdk "github.com/luminyra/ward/sdk"
)

// Service is the assembled ward process. srv runs it: migrations first,
// then the mail relay, the webhook dispatcher, housekeeping and the server, with
// readiness tied to the database. The internal listener starts before them all
// and stops after. The container closes the resources after Run returns.
type Service struct {
	lifecycle *srv.App
	server    *rest.Server
	internal  *srv.HTTPServer // nil when disabled
	auth      *rpc.Auth
	webhooks  *webhook.Webhooks
	logger    *slog.Logger
}

// Watch reloads live while the service runs, and applies what a reload
// changes of admin_token and webhooks. A change of any other setting is
// logged as one that waits for a restart; an invalid configuration is
// logged and not applied. Call Watch before Run.
func (s *Service) Watch(live *conf.Live[Config]) {
	live.OnChange(func(_, next *Config) {
		if err := s.Apply(*next); err != nil {
			s.logger.Error("configuration not applied", slog.Any("error", err))
			return
		}
		s.logger.Info("configuration reloaded", slog.Int("webhooks", len(next.Webhooks)))
	})
	live.OnError(func(err error) {
		if errors.Is(err, conf.ErrRestart) {
			s.logger.Warn("configuration change takes effect after a restart", slog.Any("error", err))
			return
		}
		s.logger.Error("configuration not reloaded; the previous one stays", slog.Any("error", err))
	})
	s.lifecycle.Add(srv.Worker("config", live.Run))
}

// Apply puts cfg's admin_token and webhooks into effect, for the calls and
// events that come next.
func (s *Service) Apply(cfg Config) error {
	static, err := cfg.staticWebhooks()
	if err != nil {
		return err
	}
	s.webhooks.SetStatic(static)
	s.auth.SetAdminToken(cfg.AdminToken)
	return nil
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
		logger, db, cfg := c.Need[*slog.Logger](), c.Need[*cask.DB](), c.Need[Config]()
		discoverer, announcer, err := discovery.Join(cfg.Discovery, "ward", nil, logger)
		if err != nil {
			return nil, srv.UsageError(fmt.Errorf("discovery: %w", err))
		}
		// The HTTP listener is a service of its own, ward-http, for the
		// callers of the delegation API and the gateway.
		var httpAnnouncer *disc.Announcer
		if cfg.Discovery.Enabled && cfg.HTTP.Announce != "" {
			httpCfg := cfg.Discovery
			httpCfg.Address = cfg.HTTP.Announce
			if _, httpAnnouncer, err = discovery.Join(httpCfg, "ward-http", map[string]string{disc.MetaProtocol: "http"}, logger); err != nil {
				return nil, srv.UsageError(fmt.Errorf("discovery: %w", err))
			}
		}
		id, err := workload.New(cfg.Identity, "ward", logger)
		if err != nil {
			return nil, srv.UsageError(fmt.Errorf("identity: %w", err))
		}
		life := srv.Config{Logger: logger}
		if announcer != nil {
			// The announcer withdraws the registration before ward drains,
			// within its own timeout.
			life.WithdrawTimeout = cmp.Or(cfg.Discovery.Announce.Timeout, 5*time.Second)
		}
		lifecycle, err := srv.New(life)
		if err != nil {
			return nil, srv.UsageError(fmt.Errorf("lifecycle: %w", err))
		}
		server, auth, err := newServer(c, lifecycle, id, discoverer)
		if err != nil {
			return nil, err
		}
		relay, err := newRelay(c)
		if err != nil {
			return nil, err
		}
		events, err := newEventRelay(c)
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
		service := &Service{lifecycle: lifecycle, server: server, auth: auth, webhooks: c.Need[*webhook.Webhooks](), logger: logger}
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
		)
		if events != nil {
			lifecycle.Add(srv.Serve("event-relay", events))
		}
		lifecycle.Add(
			srv.Serve("webhooks", webhooks),
			srv.Serve("text-messages", texts),
			srv.Serve("housekeeping", newHousekeeping(c, webhooks, texts)),
			srv.Serve("server", server),
		)
		if announcer != nil {
			lifecycle.Add(srv.Serve("announce", announcer))
		}
		if httpAnnouncer != nil {
			lifecycle.Add(srv.Serve("announce-http", httpAnnouncer))
		}
		if id != nil {
			// Renewed certificates take effect without a restart.
			lifecycle.Add(srv.Worker("identity", id.Run))
		}
		return service, nil
	})
}

// newServer serves ward's RPCs over gRPC and HTTP/JSON. Browsers reach the
// gateway through the apps' cross-origin policy, with refresh tokens in
// cookies. Behind trusted proxies, the client is the address they report.
// Requests are logged at Info, and at Error only when ward fails: a 4xx is
// ward refusing a bad request, not a warning. Without the access log, only
// the requests that warn or fail are.
func newServer(c *ioc.Container, lifecycle *srv.App, id *workload.Identity, discoverer disc.Discoverer) (*rest.Server, *rpc.Auth, error) {
	cfg, logger := c.Need[Config](), c.Need[*slog.Logger]()
	// The lookups that identify callers and check origins are cached.
	directory := apps.Directory{Reads: c.Need[*appcache.ReadModel]()}
	cors := gateway.CORS(directory, logger, c.Need[limits]().client)
	users, err := rpc.RememberRejections(c.Need[*sessions.Service](), cfg.AuthCache.Capacity)
	if err != nil {
		return nil, nil, err
	}
	if _, err := otelmemo.Observe(c.Need[*telemetry.Instruments](), "rejected_tokens", users); err != nil {
		return nil, nil, err
	}
	messages, err := rpc.Translations()
	if err != nil {
		return nil, nil, err
	}
	services, err := newServices(c)
	if err != nil {
		return nil, nil, err
	}
	handlers, err := newProvider(c, directory, messages, services)
	if err != nil {
		return nil, nil, err
	}
	// The keys of access tokens alone; see jwt.Keys.
	handlers["GET /.well-known/jwks.json"] = c.Need[jwt.Keys]().Access.Handler(5 * time.Minute)
	if cfg.CofferOrigin != "" {
		keys := c.Need[jwt.Keys]().Access
		db := c.Need[*cask.DB]().Pool()
		limiter := c.Need[limits]().client
		authenticate := func(ctx context.Context, token string) (authz.Actor, error) {
			who, err := users.Authenticate(ctx, token, rpc.AccessCheck(limiter, netip.Addr{}))
			if errors.Is(err, session.ErrInvalidAccessToken) {
				return authz.Actor{}, authz.ErrDenied
			}
			if err != nil {
				return authz.Actor{}, err
			}
			// Match the token's organization to the live session. A switch
			// must not give a pre-switch token access to the new organization.
			verifier, err := seal.NewVerifier(seal.VerifierConfig{Issuer: cfg.Issuer, Audience: []string{who.AppID.String()}, Types: []string{seal.AccessTokenType}, Keys: keys})
			if err != nil {
				return authz.Actor{}, err
			}
			claims, err := verifier.Verify(ctx, token)
			if err != nil {
				return authz.Actor{}, authz.ErrDenied
			}
			id, err := sdk.IdentityOf(claims)
			if err != nil {
				return authz.Actor{}, authz.ErrDenied
			}
			var org string
			if err := db.QueryRowContext(ctx, "SELECT COALESCE(organization_id::text,'') FROM sessions WHERE id=$1 AND ended_at IS NULL", id.SessionID).Scan(&org); err != nil {
				return authz.Actor{}, err
			}
			if id.OrganizationID != org {
				return authz.Actor{}, authz.ErrDenied
			}
			return authz.Actor{App: id.AppID, User: id.UserID, Org: org, Session: id.SessionID}, nil
		}
		coffer, err := cofferClient(c, cfg.CofferOrigin, id, discoverer, services)
		if err != nil {
			return nil, nil, err
		}
		lifecycle.Add(srv.Hook("coffer-client", nil, func(context.Context) error { coffer.Close(); return nil }))
		client, err := authz.NewClientWith(coffer.Origin, coffer.Client)
		if err != nil {
			return nil, nil, srv.UsageError(fmt.Errorf("coffer_origin: %w", err))
		}
		// With an identity, only the services that own the resources ask.
		var callers []string
		if id != nil {
			callers = []string{"coffer", "atoll"}
		}
		handlers[authz.Prefix] = authz.NewHandler(db, authenticate, client, callers...)
	}

	auth := rpc.NewAuth(directory, users, cfg.AdminToken)
	middleware := rpc.Middleware(auth, c.Need[limits]().client, logger, mw.LogConfig{Quiet: !cfg.AccessLog}, messages)
	httpMiddleware := []func(http.Handler) http.Handler{sl.HTTPMiddleware(logger, requestLog(cfg))}
	if id != nil {
		// The calling service, by its certificate or service token, apart
		// from the app or user in authorization.
		middleware = append([]mw.Server{mw.Workload(id.Authenticate)}, middleware...)
		httpMiddleware = append(httpMiddleware, id.HTTP)
	}
	server := rest.NewServer(rest.ServerOptions{
		Translator: messages,
		GRPCAddr:   cfg.GRPC.Addr, HTTPAddr: cfg.HTTP.Addr, Logger: logger,
		Middleware: middleware,
		GRPCTLS:    id.ServerTLS(), TLSConfig: id.ServerTLS(),
		// The cross-origin policy is the apps' own, enforced by cors.
		Gateway: rest.Options{
			ForwardHeaders:   []string{rpc.AppHeader, rpc.ClientIPHeader, rpc.ClientUserAgentHeader, rpc.UserAgentHeader},
			AllowCrossOrigin: true,
		},
		WrapGateway:     func(h http.Handler) http.Handler { return cors(gateway.SessionCookies(gateway.UserAgent(h))) },
		Handlers:        handlers,
		Ready:           lifecycle.ReadyHandler(),
		HTTPMiddleware:  httpMiddleware,
		Instrumentation: oteltrans.Instrumentation(c.Need[*telemetry.Instruments]()),
		TrustedProxies:  cfg.HTTP.TrustedProxies,
	})
	account, signIns, operator := c.Need[*accounts.Service](), c.Need[*sessions.Service](), c.Need[*accounts.Operator]()
	return server, auth, rpc.RegisterServices(server.Gateway(), rpc.Servers{
		User:      rpc.NewUserServer(account, operator, signIns),
		Account:   rpc.NewAccountServer(account, signIns),
		Session:   rpc.NewSessionServer(signIns),
		App:       rpc.NewAppServer(c.Need[*apps.Manager]()),
		UserAdmin: rpc.NewUserAdminServer(operator),
		Access:    rpc.NewAccessServer(c.Need[*access.Service]()),
		Machine:   rpc.NewMachineServer(c.Need[*machines.Service]()),
	})
}

// hintParameters are the OpenID parameters that name a user, which the
// request log masks besides sl.SecretKeys.
var hintParameters = []string{"id_token_hint", "login_hint"}

// requestLog configures the request log: at Info, and at Error only when
// ward fails, with the OpenID hints masked; without the access log, only
// the requests that fail.
func requestLog(cfg Config) sl.HTTPConfig {
	return sl.HTTPConfig{Level: sl.ServerErrorLevel, Quiet: !cfg.AccessLog, SecretKeys: hintParameters}
}

// newProvider returns the routes that make ward an OpenID Provider: its
// authorization endpoints and login page.
func newProvider(c *ioc.Container, directory apps.Directory, messages *glot.Bundle, services *jwt.Services) (map[string]http.Handler, error) {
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
		Services: services,
		Machines: c.Need[*machines.Service](),
	})
	if err != nil {
		return nil, err
	}
	return provider.Handlers(), nil
}

// newServices issues the service tokens of the configured accounts, and
// ward's own.
func newServices(c *ioc.Container) (*jwt.Services, error) {
	cfg := c.Need[Config]()
	accounts := make([]jwt.ServiceAccount, 0, len(cfg.Services.Accounts))
	for _, a := range cfg.Services.Accounts {
		accounts = append(accounts, jwt.ServiceAccount{Name: a.Name, SecretHash: a.SecretHash, Audiences: a.Audiences, Scopes: a.Scopes})
	}
	domain := cmp.Or(cfg.Identity.TrustDomain, workload.DefaultTrustDomain)
	services, err := jwt.NewServices(cfg.Issuer, c.Need[jwt.Keys](), domain, cmp.Or(cfg.Services.TokenTTL, 5*time.Minute), accounts, c.Need[clock.Clock]())
	if err != nil {
		return nil, srv.UsageError(fmt.Errorf("services: %w", err))
	}
	return services, nil
}

// cofferClient calls Coffer at origin, or at the instances of disc:///coffer,
// with ward's identity: mutual TLS and ward's own service tokens.
func cofferClient(c *ioc.Container, origin string, id *workload.Identity, discoverer disc.Discoverer, services *jwt.Services) (*oteltrans.HTTPClient, error) {
	ins := c.Need[*telemetry.Instruments]()
	client, err := oteltrans.NewHTTPClient(ins, oteltrans.HTTPConfig{
		Name: "coffer", Target: origin, Discoverer: discoverer, Identity: id,
		Timeout: 5 * time.Second, Metrics: otelresil.New(ins),
	})
	if err != nil {
		return nil, srv.UsageError(fmt.Errorf("coffer_origin: %w", err))
	}
	if id != nil {
		client.Transport = serviceToken{next: client.Transport, source: services.Source("coffer")}
	}
	return client, nil
}

// serviceToken sends a service token of ward's in workload.Header.
type serviceToken struct {
	next   http.RoundTripper
	source seal.TokenSource
}

func (t serviceToken) RoundTrip(r *http.Request) (*http.Response, error) {
	token, err := t.source.Token(r.Context())
	if err != nil {
		if r.Body != nil {
			_ = r.Body.Close()
		}
		return nil, err
	}
	r = r.Clone(r.Context())
	r.Header.Set(workload.Header, "Bearer "+token)
	return t.next.RoundTrip(r)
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
	return webhook.NewDispatcher(c.Need[*hail.Queue](), c.Need[*webhook.Webhooks](), c.Need[*slog.Logger](),
		tracedDelivery(c.Need[*telemetry.Instruments]()))
}

// tracedDelivery traces each attempt in the trace that queued the message,
// which the outbox or the queue stored with it, and measures the outcomes.
func tracedDelivery(ins *telemetry.Instruments) hail.DispatcherConfig {
	return hail.DispatcherConfig{
		Extract:    otelhail.Extract(ins),
		Middleware: []hail.Middleware{otelhail.Middleware(ins)},
		OnOutcome:  otelhail.OnOutcome(ins, nil),
	}
}

// newTextDispatcher hands committed text messages to the SMS endpoint. With
// none configured, nothing is queued for it.
func newTextDispatcher(c *ioc.Container) (*hail.Dispatcher, error) {
	endpoint, err := c.Need[Config]().SMS.endpoint()
	if err != nil {
		return nil, err
	}
	return sms.NewDispatcher(c.Need[textQueue]().Queue, endpoint, c.Need[*slog.Logger](),
		tracedDelivery(c.Need[*telemetry.Instruments]()))
}

// expiredBatch is how many expired sessions housekeeping ends in one
// transaction.
const expiredBatch = 500

// newHousekeeping ends the sessions whose refresh token expired, telling
// apps of each, and deletes expired sessions, one-time tokens and codes,
// waiting sign-ins, passkey challenges, authorization codes, sign-ins with providers, machines' enrollment codes and used assertions, rate limit counts, security and machine events past their retention, and webhooks and
// text messages long past theirs, hourly.
func newHousekeeping(c *ioc.Container, webhooks, texts *hail.Dispatcher) *tick.Scheduler {
	sessions, tokens := c.Need[*persistence.SessionRepository](), c.Need[*persistence.LinkTokenRepository]()
	ending := c.Need[*changes.Sessions]()
	clk, counters := c.Need[clock.Clock](), c.Need[rateCounters]()
	events, retention := c.Need[*persistence.EventRepository](), c.Need[Config]().Events.Retention
	challenges := c.Need[*persistence.ChallengeRepository]()
	pending := c.Need[*persistence.PendingRepository]()
	passkeys := c.Need[*persistence.PasskeyChallengeRepository]()
	codes := c.Need[*persistence.CodeRepository]()
	flows := c.Need[*persistence.FlowRepository]()
	machineStore := c.Need[*persistence.MachineRepository]()
	ins := c.Need[*telemetry.Instruments]()
	s := &tick.Scheduler{Logger: c.Need[*slog.Logger](), Observe: oteltick.Observe(ins, nil)}
	s.Add(oteltick.Job(ins, tick.Job{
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
			_, machineErr := machineStore.DeleteExpired(ctx, clk.Now())
			_, machineEventErr := machineStore.DeleteEventsBefore(ctx, clk.Now().Add(-retention))
			return errors.Join(sessionErr, tokenErr, limitErr, eventErr, codeErr, pendingErr, passkeyErr, grantErr, flowErr,
				machineErr, machineEventErr,
				webhooks.Sweep(ctx), texts.Sweep(ctx))
		},
	}))
	return s
}

// endExpired ends every session whose refresh token expired before now, a
// batch at a time.
func endExpired(ctx context.Context, sessions *changes.Sessions, now time.Time) error {
	for {
		ended, err := sessions.EndExpired(ctx, now, expiredBatch)
		if err != nil || len(ended) < expiredBatch {
			return err
		}
	}
}
