package ward

import (
	"github.com/luminyra/cask"
	"github.com/luminyra/ioc"
	"github.com/luminyra/seal"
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
	"github.com/luminyra/ward/internal/domain/session"
	"github.com/luminyra/ward/pkg/clock"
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
			Login:   sessioncmd.NewLoginHandler(users, sessions, hasher, issuer, policy, clk),
			Refresh: sessioncmd.NewRefreshHandler(users, sessions, issuer, policy, clk),
			Logout:  sessioncmd.NewLogoutHandler(sessions, clk),
		}, nil
	})
	c.Provide(func(c *ioc.Container) (appbus.CommandBus, error) {
		apps, clk := c.Need[*persistence.AppRepository](), c.Need[clock.Clock]()
		keys := persistence.NewSecretKeyRepository(c.Need[*cask.DB]())
		return appbus.CommandBus{
			CreateApp:         appcmd.NewCreateAppHandler(apps, clk),
			SetAllowedOrigins: appcmd.NewSetAllowedOriginsHandler(apps),
			SetEmailLinks:     appcmd.NewSetEmailLinksHandler(apps),
			CreateSecretKey:   appcmd.NewCreateSecretKeyHandler(apps, keys, clk),
			RevokeSecretKey:   appcmd.NewRevokeSecretKeyHandler(apps, keys, clk),
		}, nil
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
