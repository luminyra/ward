package ward

import (
	"errors"
	"log/slog"

	"github.com/luminyra/cask"
	"github.com/luminyra/hail"
	"github.com/luminyra/ioc"
	"github.com/luminyra/obs/otelmemo"
	"github.com/luminyra/obs/otelresil"
	"github.com/luminyra/obs/telemetry"
	"github.com/luminyra/srv"
	"github.com/luminyra/ward/internal/adapter/appcache"
	"github.com/luminyra/ward/internal/adapter/beacon"
	"github.com/luminyra/ward/internal/adapter/breach"
	"github.com/luminyra/ward/internal/adapter/changes"
	"github.com/luminyra/ward/internal/adapter/icon"
	"github.com/luminyra/ward/internal/adapter/jwt"
	"github.com/luminyra/ward/internal/adapter/mail"
	"github.com/luminyra/ward/internal/adapter/openid"
	"github.com/luminyra/ward/internal/adapter/password"
	"github.com/luminyra/ward/internal/adapter/persistence"
	"github.com/luminyra/ward/internal/adapter/webhook"
	"github.com/luminyra/ward/internal/adapter/wechat"
	"github.com/luminyra/ward/internal/application/access"
	"github.com/luminyra/ward/internal/application/accounts"
	"github.com/luminyra/ward/internal/application/apps"
	"github.com/luminyra/ward/internal/application/clients"
	"github.com/luminyra/ward/internal/application/codes"
	"github.com/luminyra/ward/internal/application/federation"
	"github.com/luminyra/ward/internal/application/machines"
	"github.com/luminyra/ward/internal/application/reports"
	"github.com/luminyra/ward/internal/application/sessions"
	"github.com/luminyra/ward/internal/application/usecase"
	"github.com/luminyra/ward/internal/domain/session"
	"github.com/luminyra/ward/internal/port/oidc"
	"github.com/luminyra/ward/internal/port/rpc"
	"github.com/luminyra/ward/pkg/clock"
	"github.com/luminyra/writ"
	"github.com/luminyra/writ/otelwrit"
)

// breaches checks new passwords as cfg says.
func breaches(cfg PasswordConfig, logger *slog.Logger) accounts.Breaches {
	if cfg.BreachCheckURL == "" {
		return breach.Off{}
	}
	return breach.NewRangeAPI(cfg.BreachCheckURL, logger)
}

// commandLayers are the outermost layers of every command: a span and a
// duration for each call, then a log line, at info for a caller's refusal.
type commandLayers []writ.Layer

func registerUseCases(c *ioc.Container) {
	c.Provide(func(c *ioc.Container) (*beacon.Client, error) {
		cfg := c.Need[Config]()
		client, err := beacon.New(cfg.BeaconURL, cfg.BeaconTokens)
		if err != nil {
			return nil, srv.UsageError(err)
		}
		return client, nil
	})
	c.Provide(func(c *ioc.Container) (*beacon.Invitations, error) {
		db, box := c.Need[*cask.DB](), c.Need[invitationOutbox]()
		return beacon.NewInvitations(c.Need[*beacon.Client](), db, box.TxPublisher(db.TxOf), box.Wake), nil
	})
	c.Provide(func(c *ioc.Container) (commandLayers, error) {
		return commandLayers{otelwrit.Middleware(c.Need[*telemetry.Instruments]()), writ.Log(c.Need[*slog.Logger](), writ.RefusedWhen(usecase.Refused(rpc.Status)))}, nil
	})
	c.Provide(func(c *ioc.Container) (limits, error) {
		return newLimits(c.Need[Config]().RateLimits, c.Need[rateCounters](), c.Need[*slog.Logger](), otelresil.New(c.Need[*telemetry.Instruments]()))
	})
	c.Provide(func(c *ioc.Container) (*accounts.Service, error) {
		return &accounts.Service{
			Invitations: c.Need[*beacon.Invitations](),
			Users:       c.Need[*changes.Users](),
			Apps:        c.Need[*persistence.AppRepository](),
			Tokens:      c.Need[*persistence.LinkTokenRepository](),
			Sessions:    c.Need[*changes.Sessions](),
			Hasher:      c.Need[*password.Argon2Hasher](),
			Mailer:      c.Need[*mail.Outbox](),
			Codes:       c.Need[*codes.Service](),
			Events:      c.Need[*persistence.EventRepository](),
			Factors:     c.Need[*persistence.FactorRepository](),
			Pending:     c.Need[*persistence.PendingRepository](),

			Passkeys:          c.Need[*persistence.PasskeyRepository](),
			PasskeyChallenges: c.Need[*persistence.PasskeyChallengeRepository](),
			Identities:        c.Need[*persistence.IdentityRepository](),

			Breaches: breaches(c.Need[Config]().Passwords, c.Need[*slog.Logger]()),
			Pages:    oidc.Pages(c.Need[Config]().Issuer),
			Throttle: c.Need[limits]().mail,
			// A signed-in user's password guesses and sign-ins share a budget.
			Guesses: c.Need[limits]().login,
			Tx:      c.Need[*usecase.Unit](),
			Clock:   c.Need[clock.Clock](),
			Admins:  c.Need[*access.Admins](),
		}, nil
	})
	c.Provide(func(c *ioc.Container) (*accounts.Operator, error) {
		return &accounts.Operator{
			Users:      c.Need[*changes.Users](),
			Apps:       c.Need[*persistence.AppRepository](),
			Sessions:   c.Need[*changes.Sessions](),
			Tokens:     c.Need[*persistence.LinkTokenRepository](),
			Events:     c.Need[*persistence.EventRepository](),
			Factors:    c.Need[*persistence.FactorRepository](),
			Pending:    c.Need[*persistence.PendingRepository](),
			Passkeys:   c.Need[*persistence.PasskeyRepository](),
			Identities: c.Need[*persistence.IdentityRepository](),
			Mailer:     c.Need[*mail.Outbox](),
			Hashes:     c.Need[*password.Argon2Hasher](),
			Hasher:     c.Need[*password.Argon2Hasher](),
			Breaches:   breaches(c.Need[Config]().Passwords, c.Need[*slog.Logger]()),
			Tx:         c.Need[*usecase.Unit](),
			Clock:      c.Need[clock.Clock](),
			Admins:     c.Need[*access.Admins](),
			Layers:     c.Need[commandLayers](),
		}, nil
	})
	c.Provide(func(c *ioc.Container) (*sessions.Service, error) {
		cfg, clk := c.Need[Config](), c.Need[clock.Clock]()
		issuer, err := jwt.NewIssuer(cfg.Issuer, c.Need[jwt.Keys](), cfg.Tokens.AccessTTL, clk)
		if err != nil {
			return nil, err
		}
		origin, err := oidc.Origin(cfg.Issuer)
		if err != nil {
			return nil, err
		}
		resources, err := cfg.MCP.resources(cfg.Console)
		if err != nil {
			return nil, err
		}
		return &sessions.Service{
			Invitations: c.Need[*beacon.Invitations](),
			Users:       c.Need[*changes.Users](),
			Apps:        c.Need[*persistence.AppRepository](),
			Sessions:    c.Need[*changes.Sessions](),
			Pushes:      c.Need[*changes.Pushes](),
			Hasher:      c.Need[*password.Argon2Hasher](),
			Issuer:      issuer,
			IDs:         issuer,
			Verifier:    jwt.NewVerifier(cfg.Issuer, c.Need[jwt.Keys](), clk),
			AuthCodes:   c.Need[*persistence.CodeRepository](),
			Resources:   resources,
			Origin:      origin,
			Events:      c.Need[*persistence.EventRepository](),
			Roles:       c.Need[*persistence.OrgRepository](),
			Codes:       c.Need[*codes.Service](),
			Links:       c.Need[*persistence.LinkTokenRepository](),
			Throttle:    c.Need[limits]().login,
			Factors:     c.Need[*persistence.FactorRepository](),
			Pending:     c.Need[*persistence.PendingRepository](),
			Guesses:     c.Need[limits]().factors,

			Passkeys:          c.Need[*persistence.PasskeyRepository](),
			PasskeyChallenges: c.Need[*persistence.PasskeyChallengeRepository](),
			DeviceLogins:      c.Need[*persistence.DeviceLoginRepository](),
			DeviceThrottle:    c.Need[limits]().devices,
			Identities:        c.Need[*persistence.IdentityRepository](),

			Tx:     c.Need[*usecase.Unit](),
			Policy: session.Policy{Idle: cfg.Tokens.RefreshTTL, Lifetime: cfg.Tokens.SessionTTL, ReuseGrace: cfg.Tokens.RefreshReuseGrace},
			Clock:  clk,
		}, nil
	})
	c.Provide(func(c *ioc.Container) (*clients.Service, error) {
		return &clients.Service{
			Clients:      c.Need[*persistence.ClientRepository](),
			Throttle:     c.Need[limits]().registrations,
			RedirectURIs: c.Need[Config]().MCP.RedirectURIs,
			Clock:        c.Need[clock.Clock](),
		}, nil
	})
	c.Provide(func(c *ioc.Container) (*federation.Service, error) {
		clk := c.Need[clock.Clock]()
		wc := c.Need[Config]().WeChat
		return &federation.Service{
			Apps:        c.Need[*persistence.AppRepository](),
			Flows:       c.Need[*persistence.FlowRepository](),
			Upstream:    openid.New(clk),
			WeChat:      wechat.New(wechat.Config{OpenURL: wc.OpenURL, APIURL: wc.APIURL, Timeout: wc.Timeout}),
			RedirectURI: oidc.RedirectURI(c.Need[Config]().Issuer),
			Clock:       clk,
		}, nil
	})
	c.Provide(func(c *ioc.Container) (*access.Service, error) {
		return &access.Service{
			Apps:   c.Need[*persistence.AppRepository](),
			Users:  c.Need[*changes.Users](),
			Orgs:   c.Need[*persistence.OrgRepository](),
			Clock:  c.Need[clock.Clock](),
			Admins: c.Need[*access.Admins](),
			Tx:     c.Need[*usecase.Unit](),
			Layers: c.Need[commandLayers](),
		}, nil
	})
	c.Provide(func(c *ioc.Container) (*jwt.Machines, error) {
		cfg := c.Need[Config]()
		return jwt.NewMachines(cfg.Issuer, oidc.TokenURL(cfg.Issuer), c.Need[jwt.Keys](), cfg.Machines.TokenTTL, c.Need[clock.Clock]())
	})
	c.Provide(func(c *ioc.Container) (*machines.Service, error) {
		signer := c.Need[*jwt.Machines]()
		return &machines.Service{
			Apps:          c.Need[*persistence.AppRepository](),
			Users:         c.Need[*changes.Users](),
			Orgs:          c.Need[*persistence.OrgRepository](),
			Machines:      c.Need[*changes.Machines](),
			Tokens:        signer,
			Assertions:    signer,
			Throttle:      c.Need[limits]().machines,
			EnrollmentTTL: c.Need[Config]().Machines.EnrollmentTTL,
			Tx:            c.Need[*usecase.Unit](),
			Clock:         c.Need[clock.Clock](),
			Layers:        c.Need[commandLayers](),
		}, nil
	})
	c.Provide(func(c *ioc.Container) (*reports.Service, error) {
		return &reports.Service{
			Apps:    c.Need[*persistence.AppRepository](),
			Users:   c.Need[*persistence.UserRepository](),
			Reports: changes.NewReports(c.Need[*persistence.ReportRepository](), c.Need[*usecase.Unit]()),
			Tx:      c.Need[*usecase.Unit](),
			Clock:   c.Need[clock.Clock](),
			Layers:  c.Need[commandLayers](),
		}, nil
	})
	c.Provide(func(c *ioc.Container) (*apps.Manager, error) {
		db, queue := c.Need[*cask.DB](), c.Need[*hail.Queue]()
		hooks := c.Need[*persistence.WebhookRepository]()
		return &apps.Manager{
			Templates: c.Need[*persistence.MailTemplateRepository](),
			Layouts:   mail.Layouts{},
			IconMaker: icon.New(),
			Icons:     c.Need[*persistence.IconRepository](),
			Events:    c.Need[*persistence.AppEventRepository](),
			Tx:        db,
			Console:   c.Need[*access.Admins]().AppID,
			Invites:   c.Need[*beacon.Client](),
			// An app or a webhook deleted goes with the webhooks it has yet
			// to be sent.
			Apps:     webhook.NewApps(changes.NewApps(c.Need[*persistence.AppRepository](), c.Need[*usecase.Unit](), c.Need[clock.Clock]()), hooks, queue),
			Webhooks: webhook.NewRepository(hooks, queue),
			Keys:     persistence.NewSecretKeyRepository(db),
			Reads:    persistence.NewAppReadModel(db),
			Cache:    c.Need[*appcache.ReadModel](),
			Clock:    c.Need[clock.Clock](),
			Defaults: defaultsOf(c.Need[Config]()),
			Layers:   c.Need[commandLayers](),
		}, nil
	})
	c.Provide(func(c *ioc.Container) (*appcache.Icons, error) {
		icons, err := appcache.NewIcons(c.Need[*persistence.IconRepository]())
		if err != nil {
			return nil, err
		}
		if _, err := otelmemo.Observe(c.Need[*telemetry.Instruments](), "icons", icons); err != nil {
			return nil, errors.Join(err, icons.Close())
		}
		return icons, nil
	})
	c.Provide(func(c *ioc.Container) (*appcache.ReadModel, error) {
		cfg, err := authCaches(c)
		if err != nil {
			return nil, err
		}
		m, err := appcache.New(persistence.NewAppReadModel(c.Need[*cask.DB]()),
			cfg)
		if err != nil {
			return nil, err
		}
		apps, keys, origins := m.Caches()
		ins := c.Need[*telemetry.Instruments]()
		for name, cache := range map[string]otelmemo.Cache{"apps": apps, "secret_keys": keys, "origins": origins} {
			if _, err := otelmemo.Observe(ins, name, cache); err != nil {
				return nil, errors.Join(err, m.Close())
			}
		}
		return m, nil
	})
}
