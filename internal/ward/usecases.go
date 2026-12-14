package ward

import (
	"context"
	"uuid"

	"github.com/luminyra/cask"
	"github.com/luminyra/ioc"
	"github.com/luminyra/seal"
	"github.com/luminyra/ward/internal/adapter/appcache"
	"github.com/luminyra/ward/internal/adapter/jwt"
	"github.com/luminyra/ward/internal/adapter/mail"
	"github.com/luminyra/ward/internal/adapter/password"
	"github.com/luminyra/ward/internal/adapter/persistence"
	appbus "github.com/luminyra/ward/internal/application/app"
	appcmd "github.com/luminyra/ward/internal/application/app/command"
	appquery "github.com/luminyra/ward/internal/application/app/query"
	sessionbus "github.com/luminyra/ward/internal/application/session"
	sessioncmd "github.com/luminyra/ward/internal/application/session/command"
	userbus "github.com/luminyra/ward/internal/application/user"
	usercmd "github.com/luminyra/ward/internal/application/user/command"
	"github.com/luminyra/ward/internal/domain/app"
	"github.com/luminyra/ward/internal/domain/session"
	"github.com/luminyra/ward/pkg/clock"
	"github.com/luminyra/ward/pkg/usecase"
)

func registerUseCases(c *ioc.Container) {
	c.Provide(func(c *ioc.Container) (userbus.CommandBus, error) {
		users, sessions := c.Need[*persistence.UserRepository](), c.Need[*persistence.SessionRepository]()
		hasher := c.Need[*password.Argon2Hasher]()
		m := usercmd.NewMailing(c.Need[*persistence.AppRepository](), c.Need[*persistence.LinkTokenRepository](),
			c.Need[*mail.Outbox](), c.Need[*cask.DB](), c.Need[clock.Clock]())
		return userbus.CommandBus{
			Register:                usercmd.NewRegisterHandler(users, hasher, m),
			VerifyEmail:             usercmd.NewVerifyEmailHandler(users, m),
			ResendVerificationEmail: usercmd.NewResendVerificationEmailHandler(users, m),
			RequestPasswordReset:    usercmd.NewRequestPasswordResetHandler(users, m),
			ResetPassword:           usercmd.NewResetPasswordHandler(users, hasher, sessions, m),
		}, nil
	})
	c.Provide(func(c *ioc.Container) (sessionbus.CommandBus, error) {
		cfg, clk := c.Need[Config](), c.Need[clock.Clock]()
		users, sessions := c.Need[*persistence.UserRepository](), c.Need[*persistence.SessionRepository]()
		issuer, err := jwt.NewIssuer(cfg.Issuer, c.Need[*seal.KeyRing](), cfg.Tokens.AccessTTL, clk)
		if err != nil {
			return sessionbus.CommandBus{}, err
		}
		hasher := c.Need[*password.Argon2Hasher]()
		policy := session.Policy{Idle: cfg.Tokens.RefreshTTL, Lifetime: cfg.Tokens.SessionTTL, ReuseGrace: cfg.Tokens.RefreshReuseGrace}
		return sessionbus.CommandBus{
			Login:   sessioncmd.NewLoginHandler(users, sessions, hasher, issuer, c.Need[*cask.DB](), policy, clk),
			Refresh: sessioncmd.NewRefreshHandler(users, sessions, issuer, policy, clk),
			Logout:  sessioncmd.NewLogoutHandler(sessions, clk),
		}, nil
	})
	c.Provide(func(c *ioc.Container) (appbus.CommandBus, error) {
		apps, clk := c.Need[*persistence.AppRepository](), c.Need[clock.Clock]()
		keys := persistence.NewSecretKeyRepository(c.Need[*cask.DB]())
		return forgetChanges(appbus.CommandBus{
			CreateApp:         appcmd.NewCreateAppHandler(apps, clk),
			SetAllowedOrigins: appcmd.NewSetAllowedOriginsHandler(apps),
			SetEmailLinks:     appcmd.NewSetEmailLinksHandler(apps),
			CreateSecretKey:   appcmd.NewCreateSecretKeyHandler(apps, keys, clk),
			RevokeSecretKey:   appcmd.NewRevokeSecretKeyHandler(apps, keys, clk),
		}, c.Need[*appcache.ReadModel]()), nil
	})
	// The lookups that identify callers and check origins go through the
	// cache; the operator's reads, through the query bus, do not.
	c.Provide(func(c *ioc.Container) (*appcache.ReadModel, error) {
		cfg := c.Need[Config]().AuthCache
		return appcache.New(persistence.NewAppReadModel(c.Need[*cask.DB]()),
			appcache.Config{TTL: cfg.TTL, SecretKeyTTL: cfg.SecretKeyTTL, Capacity: cfg.Capacity})
	})
	c.Provide(func(c *ioc.Container) (appbus.QueryBus, error) {
		apps := persistence.NewAppReadModel(c.Need[*cask.DB]())
		return appbus.QueryBus{
			GetApp:                appquery.NewGetAppHandler(apps),
			ListApps:              appquery.NewListAppsHandler(apps),
			ListSecretKeys:        appquery.NewListSecretKeysHandler(apps),
			AuthenticateSecretKey: appquery.NewAuthenticateSecretKeyHandler(apps),
			CheckOrigin:           appquery.NewCheckOriginHandler(apps),
		}, nil
	})
}

// authQueries returns the queries that identify callers and check browser
// origins, answered by the cache.
func authQueries(cache *appcache.ReadModel) appbus.QueryBus {
	return appbus.QueryBus{
		GetApp:                appquery.NewGetAppHandler(cache),
		AuthenticateSecretKey: appquery.NewAuthenticateSecretKeyHandler(cache),
		CheckOrigin:           appquery.NewCheckOriginHandler(cache),
	}
}

// forgetter drops cached lookups that a change made stale.
type forgetter interface {
	ForgetApp(id uuid.UUID)
	ForgetOrigins()
	ForgetSecretKey(digest app.Digest)
}

// forgetChanges makes the commands that change what the cache holds drop
// it, so that this instance applies the change at once. Creating a key
// needs nothing: no one could have looked up its digest before.
func forgetChanges(bus appbus.CommandBus, cache forgetter) appbus.CommandBus {
	bus.CreateApp = after(bus.CreateApp, func(_ appcmd.CreateAppCommand, a *app.App) {
		if a != nil {
			cache.ForgetApp(a.ID())
		}
	})
	bus.SetAllowedOrigins = after(bus.SetAllowedOrigins, func(cmd appcmd.SetAllowedOriginsCommand, _ *app.App) {
		cache.ForgetApp(cmd.AppID)
		cache.ForgetOrigins()
	})
	bus.SetEmailLinks = after(bus.SetEmailLinks, func(cmd appcmd.SetEmailLinksCommand, _ *app.App) {
		cache.ForgetApp(cmd.AppID)
	})
	bus.RevokeSecretKey = after(bus.RevokeSecretKey, func(_ appcmd.RevokeSecretKeyCommand, k *app.SecretKey) {
		if k != nil {
			cache.ForgetSecretKey(k.Digest())
		}
	})
	return bus
}

// after runs then once each call of next has returned, whatever its
// outcome, as a failed call may still have changed something.
func after[C, R any](next usecase.CommandWithResult[C, R], then func(C, R)) usecase.CommandWithResult[C, R] {
	return afterFunc[C, R]{next, then}
}

type afterFunc[C, R any] struct {
	next usecase.CommandWithResult[C, R]
	then func(C, R)
}

func (f afterFunc[C, R]) Handle(ctx context.Context, cmd C) (R, error) {
	r, err := f.next.Handle(ctx, cmd)
	f.then(cmd, r)
	return r, err
}
