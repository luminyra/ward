package ward

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"time"

	"github.com/luminyra/cask"
	"github.com/luminyra/conf"
	"github.com/luminyra/disc"
	discovery "github.com/luminyra/disc/consul"
	"github.com/luminyra/dove"
	"github.com/luminyra/dove/outbox"
	"github.com/luminyra/dove/smtp"
	"github.com/luminyra/glot"
	"github.com/luminyra/hail"
	"github.com/luminyra/ioc"
	"github.com/luminyra/obs/oteldove"
	"github.com/luminyra/obs/otelhail"
	"github.com/luminyra/obs/otelmemo"
	"github.com/luminyra/obs/oteltick"
	"github.com/luminyra/obs/oteltrans"
	"github.com/luminyra/obs/telemetry"
	"github.com/luminyra/resil"
	"github.com/luminyra/seal/workload"
	"github.com/luminyra/sl"
	"github.com/luminyra/srv"
	"github.com/luminyra/tick"
	"github.com/luminyra/trans/rest"
	"github.com/luminyra/trans/rpc/mw"
	"github.com/luminyra/ward/authz"
	"github.com/luminyra/ward/internal/adapter/appcache"
	"github.com/luminyra/ward/internal/adapter/beacon"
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
	"github.com/luminyra/ward/internal/application/clients"
	"github.com/luminyra/ward/internal/application/federation"
	"github.com/luminyra/ward/internal/application/machines"
	"github.com/luminyra/ward/internal/application/reports"
	"github.com/luminyra/ward/internal/application/sessions"
	"github.com/luminyra/ward/internal/domain/app"
	"github.com/luminyra/ward/internal/port/console"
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
		announcer, httpAnnouncer, err := join(cfg, logger)
		if err != nil {
			return nil, err
		}
		id, err := identity(cfg, logger)
		if err != nil {
			return nil, err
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
		server, auth, err := newServer(c, lifecycle, id)
		if err != nil {
			return nil, err
		}
		relay, err := newRelay(c)
		if err != nil {
			return nil, err
		}
		events := newEventRelay(c)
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
			srv.Hook("admission", func(ctx context.Context) error { return warnOfClosedApps(ctx, c) }, nil),
			srv.Serve("mail-relay", relay),
			srv.Serve("invitation-relay", newInvitationRelay(c.Need[invitationOutbox](), c.Need[*beacon.Client](), c.Need[baseLogger]().Logger)),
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

// join returns the announcers that register ward in Consul, nil without
// discovery: ward's gRPC listener, and with http.announce its HTTP listener,
// which is a service of its own, ward-http, for the callers of /v1/authz/ and
// the gateway.
func join(cfg Config, logger *slog.Logger) (announcer, httpAnnouncer *disc.Announcer, err error) {
	if _, announcer, err = discovery.Join(cfg.Discovery, "ward", nil, logger); err != nil {
		return nil, nil, srv.UsageError(fmt.Errorf("discovery: %w", err))
	}
	if cfg.Discovery.Enabled && cfg.HTTP.Announce != "" {
		httpCfg := cfg.Discovery
		httpCfg.Address = cfg.HTTP.Announce
		if _, httpAnnouncer, err = discovery.Join(httpCfg, "ward-http", map[string]string{disc.MetaProtocol: "http"}, logger); err != nil {
			return nil, nil, srv.UsageError(fmt.Errorf("discovery: http.announce: %w", err))
		}
	}
	return announcer, httpAnnouncer, nil
}

// identity loads ward's certificate, and returns nil when identity is off.
func identity(cfg Config, logger *slog.Logger) (*workload.Identity, error) {
	id, err := workload.New(cfg.Identity, "ward", logger)
	if err != nil {
		return nil, srv.UsageError(fmt.Errorf("identity: %w", err))
	}
	return id, nil
}

// newServer serves ward's RPCs over gRPC and HTTP/JSON. Browsers reach the
// gateway through the apps' cross-origin policy, with refresh tokens in
// cookies. Behind trusted proxies, the client is the address they report.
// Requests are logged at Info, and at Error only when ward fails: a 4xx is
// ward refusing a bad request, not a warning. Without the access log, only
// the requests that warn or fail are.
func newServer(c *ioc.Container, lifecycle *srv.App, id *workload.Identity) (*rest.Server, *rpc.Auth, error) {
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
	handlers[authz.Prefix] = newAuthz(c, users, id)

	auth := rpc.NewAuth(directory, users, c.Need[*access.Admins](), cfg.AdminToken)
	middleware := rpc.Middleware(auth, c.Need[limits]().client, c.Need[limits]().waiting, logger, mw.LogConfig{Quiet: !cfg.AccessLog}, messages)
	accessLog := sl.HTTPMiddleware(logger, requestLog(cfg))
	httpMiddleware := []func(http.Handler) http.Handler{accessLog}
	if id != nil {
		// The calling service, by its certificate or service token, apart
		// from the app or user in authorization.
		middleware = append([]mw.Server{mw.Workload(id.Authenticate)}, middleware...)
		httpMiddleware = append(httpMiddleware, id.HTTP)
	}
	// What a request passes before the gateway, from a browser and from a tool
	// of the console's MCP endpoint alike.
	wrap := func(h http.Handler) http.Handler { return cors(gateway.SessionCookies(gateway.UserAgent(h))) }
	var mcp http.Handler // set below, once the gateway has its services
	handlers[console.Path] = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { mcp.ServeHTTP(w, r) })

	server := rest.NewServer(rest.ServerOptions{
		Translator: messages,
		GRPCAddr:   cfg.GRPC.Addr, HTTPAddr: cfg.HTTP.Addr, Logger: logger,
		Middleware: middleware,
		GRPCTLS:    id.ServerTLS(), TLSConfig: id.ServerTLS(),
		// The cross-origin policy is the apps' own, enforced by cors.
		Gateway: rest.Options{
			ForwardHeaders:   []string{rpc.InviteHeader, rpc.AppHeader, rpc.ForAppHeader, rpc.ClientIPHeader, rpc.ClientUserAgentHeader, rpc.UserAgentHeader},
			AllowCrossOrigin: true,
		},
		WrapGateway:     wrap,
		Handlers:        handlers,
		Ready:           lifecycle.ReadyHandler(),
		HTTPMiddleware:  httpMiddleware,
		Instrumentation: oteltrans.Instrumentation(c.Need[*telemetry.Instruments]()),
		TrustedProxies:  cfg.HTTP.TrustedProxies,
	})
	account, signIns, operator := c.Need[*accounts.Service](), c.Need[*sessions.Service](), c.Need[*accounts.Operator]()
	cases := c.Need[*reports.Service]()
	if err := rpc.RegisterServices(server.Gateway(), rpc.Servers{
		User:      rpc.NewUserServer(account, operator, signIns, cases),
		Account:   rpc.NewAccountServer(account, signIns),
		Session:   rpc.NewSessionServer(signIns),
		App:       rpc.NewAppServer(c.Need[*apps.Manager](), func(a *app.App) string { return oidc.IconURL(cfg.Issuer, a) }, defaultsOf(cfg)),
		UserAdmin: rpc.NewUserAdminServer(operator, cases),
		Access:    rpc.NewAccessServer(c.Need[*access.Service]()),
		Machine:   rpc.NewMachineServer(c.Need[*machines.Service]()),
	}); err != nil {
		return nil, nil, err
	}
	if mcp, err = console.New(wrap(server.Gateway()), accessLog, srv.Version()); err != nil {
		return nil, nil, err
	}
	return server, auth, nil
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
	signIns := c.Need[*sessions.Service]()
	provider, err := oidc.New(oidc.Config{
		Issuer: cfg.Issuer, LookDomain: cfg.LookDomain, Apps: directory, Icons: c.Need[*appcache.Icons](), SignIns: signIns,
		Accounts:   c.Need[*accounts.Service](),
		Federation: c.Need[*federation.Service](),
		Hints:      jwt.NewVerifier(cfg.Issuer, keys, clk), PublicKeys: published, Lifetime: cfg.Tokens.SessionTTL,
		Messages: messages, Clients: c.Need[limits]().client, Clock: clk, Logger: c.Need[*slog.Logger](),
		Services: services,
		Machines: c.Need[*machines.Service](),
		// The same that the use cases check codes and sessions by.
		Registrations: c.Need[*clients.Service](), Resources: signIns.Resources,
		Memberships: c.Need[*access.Service](),
	})
	if err != nil {
		return nil, err
	}
	return provider.Handlers(), nil
}

// newServices issues the service tokens of the configured accounts.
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

// newRelay sends committed mail.
func newRelay(c *ioc.Container) (*outbox.Relay, error) {
	cfg, logger := c.Need[Config](), c.Need[*slog.Logger]()
	sender, err := newMailer(cfg, c.Need[clock.Clock](), logger, oteldove.Middleware(c.Need[*telemetry.Instruments]()))
	if err != nil {
		return nil, err
	}
	logger.Info("mail transport", slog.String("transport", cfg.Mail.Transport))
	return c.Need[*outbox.Outbox]().Relay(sender, relayConfig(cfg.Mail.Transport, logger)), nil
}

// newMailer publishes staged mail through the configured transport, but for
// mail whose link or code expired while it waited.
func newMailer(cfg Config, clk clock.Clock, logger *slog.Logger, middleware ...dove.Middleware) (dove.Publisher, error) {
	if cfg.Mail.Transport == bellTransport {
		endpoint, err := cfg.Mail.Bell.endpoint()
		if err != nil {
			return nil, err
		}
		return mail.Unexpired(mail.NewBell(endpoint, clk, logger, middleware...), clk, logger), nil
	}
	sender, err := smtp.New(cfg.SMTP, logger, middleware...)
	if err != nil {
		return nil, err
	}
	return mail.Unexpired(sender, clk, logger), nil
}

// relayConfig keeps no mail once the relay is done with it, since its links
// carry live tokens: a mail's row is deleted as soon as it is sent. Mail
// that can never be sent, such as one the server refuses with a 5xx reply
// to RCPT TO or DATA, goes to mail.DeadLetters, which logs it without its
// recipient or content, and its row is deleted too. Failures that may pass,
// such as an unreachable server, are retried until a link or code expires,
// and a notice without limit. With bell, which starts again within minutes
// and answers at once, a retry waits at most a minute.
func relayConfig(transport string, logger *slog.Logger) outbox.RelayConfig {
	cfg := outbox.RelayConfig{Interval: time.Second, Retention: -1, DeadLetter: mail.DeadLetters(logger), Logger: logger}
	if transport == bellTransport {
		cfg.Retry = resil.Retry{Attempts: 1, Delay: time.Second, MaxDelay: time.Minute}
	}
	return cfg
}

// newInvitationRelay confirms the invitations of committed accounts to Beacon,
// for as long as it takes. A row goes once Beacon took it, or stays as a dead
// letter, with the reason, for the operator: see README.md.
func newInvitationRelay(box invitationOutbox, client *beacon.Client, logger *slog.Logger) *outbox.Relay {
	return box.Relay(beacon.Confirmations(client), outbox.RelayConfig{
		Interval: time.Second, Retention: -1, Retry: resil.Retry{Attempts: 1, Delay: time.Second, MaxDelay: time.Minute},
		Logger: logger,
	})
}

// warnOfClosedApps warns of the apps that ask for invitations ward cannot check.
func warnOfClosedApps(ctx context.Context, c *ioc.Container) error {
	all, err := persistence.NewAppReadModel(c.Need[*cask.DB]()).AllApps(ctx)
	if err != nil {
		return err
	}
	for _, a := range all {
		if a.Admission() == app.InviteOnly && a.TakesSignUps() && !c.Need[*beacon.Client]().Configured(a.ID()) {
			c.Need[*slog.Logger]().WarnContext(ctx, "nobody can sign up: the app is invite_only and has no invitation key in beacon_tokens, or beacon_url is empty",
				slog.String("app", a.ID().String()), slog.String("name", a.Name()))
		}
	}
	return nil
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
// waiting sign-ins, those that wait for another device, passkey challenges, authorization codes, registrations of clients that are not used, sign-ins with providers, machines' enrollment codes and used assertions, rate limit counts, usernames held long enough, settled reports and security, machine and app events past their retention, and webhooks and
// text messages long past theirs, hourly. Every minute, it enables the users
// who were disabled until then, and every ten, it gives a username to those who
// have none in the pools that give them, such as who signed up before.
func newHousekeeping(c *ioc.Container, webhooks, texts *hail.Dispatcher) *tick.Scheduler {
	sessions, tokens := c.Need[*persistence.SessionRepository](), c.Need[*persistence.LinkTokenRepository]()
	ending := c.Need[*changes.Sessions]()
	clk, counters := c.Need[clock.Clock](), c.Need[rateCounters]()
	events, retention := c.Need[*persistence.EventRepository](), c.Need[Config]().Events.Retention
	challenges := c.Need[*persistence.ChallengeRepository]()
	pending := c.Need[*persistence.PendingRepository]()
	passkeys := c.Need[*persistence.PasskeyChallengeRepository]()
	codes := c.Need[*persistence.CodeRepository]()
	registered := c.Need[*persistence.ClientRepository]()
	flows := c.Need[*persistence.FlowRepository]()
	deviceLogins := c.Need[*persistence.DeviceLoginRepository]()
	machineStore := c.Need[*persistence.MachineRepository]()
	appEvents := c.Need[*persistence.AppEventRepository]()
	users, cases := c.Need[*persistence.UserRepository](), c.Need[*persistence.ReportRepository]()
	operator := c.Need[*accounts.Operator]()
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
			_, clientErr := registered.DeleteExpired(ctx, clk.Now())
			_, flowErr := flows.DeleteExpired(ctx, clk.Now())
			_, deviceErr := deviceLogins.DeleteExpired(ctx, clk.Now())
			_, machineErr := machineStore.DeleteExpired(ctx, clk.Now())
			_, machineEventErr := machineStore.DeleteEventsBefore(ctx, clk.Now().Add(-retention))
			_, appEventErr := appEvents.DeleteBefore(ctx, clk.Now().Add(-retention))
			_, holdErr := users.DeleteExpiredHolds(ctx)
			_, reportErr := cases.DeleteSettledBefore(ctx, clk.Now().Add(-retention))
			return errors.Join(holdErr, reportErr, deviceErr, sessionErr, tokenErr, limitErr, eventErr, codeErr, pendingErr, passkeyErr, grantErr, clientErr, flowErr,
				machineErr, machineEventErr, appEventErr,
				webhooks.Sweep(ctx), texts.Sweep(ctx))
		},
	}))
	s.Add(oteltick.Job(ins, tick.Job{
		Name: "enable-users", Schedule: tick.Every(time.Minute), Timeout: time.Minute,
		Run: func(ctx context.Context) error { return enableDue(ctx, users, operator, clk.Now()) },
	}))
	s.Add(oteltick.Job(ins, tick.Job{
		Name: "give-usernames", Schedule: tick.Every(10 * time.Minute), Timeout: 5 * time.Minute,
		Run: func(ctx context.Context) error { return giveUsernames(ctx, users, operator) },
	}))
	return s
}

// dueBatch is how many users housekeeping reads at a time who are to be
// enabled again or given a username.
const dueBatch = 100

// enableDue enables the users who were disabled until now or before, each in
// a transaction of its own.
func enableDue(ctx context.Context, users *persistence.UserRepository, operator *accounts.Operator, now time.Time) error {
	for {
		due, err := users.DueToBeEnabled(ctx, now, dueBatch)
		if err != nil {
			return err
		}
		for _, id := range due {
			err = errors.Join(err, operator.EnableDue(ctx, id))
		}
		// Those that failed are due still, and tried again in a minute.
		if err != nil || len(due) < dueBatch {
			return err
		}
	}
}

// giveUsernames gives the users one who have none in the pools that give them,
// each in a transaction of its own.
func giveUsernames(ctx context.Context, users *persistence.UserRepository, operator *accounts.Operator) error {
	for {
		unnamed, err := users.ToBeNamed(ctx, dueBatch)
		if err != nil {
			return err
		}
		for _, u := range unnamed {
			err = errors.Join(err, operator.GiveUsername(ctx, u.AppID, u.UserID))
		}
		// Those that failed have none still, and are tried again next time.
		if err != nil || len(unnamed) < dueBatch {
			return err
		}
	}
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
