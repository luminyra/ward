package bootstrap

import (
	"log/slog"

	"github.com/luminyra/cask"
	"github.com/luminyra/ioc"
	"github.com/luminyra/seal"
	"github.com/luminyra/ward/internal/adapter/password"
	"github.com/luminyra/ward/internal/adapter/persistence"
	"github.com/luminyra/ward/internal/adapter/token"
	sessionbus "github.com/luminyra/ward/internal/application/session"
	"github.com/luminyra/ward/internal/application/session/command"
	"github.com/luminyra/ward/internal/domain/session"
	"github.com/luminyra/ward/internal/pkg/clock"
	"github.com/luminyra/ward/internal/pkg/usecase"
)

func registerSession(c *ioc.Container) {
	c.Provide(func(c *ioc.Container) (*persistence.SessionRepository, error) {
		d := &deps{c: c}
		db := need[*cask.DB](d)
		if d.err != nil {
			return nil, d.err
		}
		return persistence.NewSessionRepository(db), nil
	})
	c.Provide(func(c *ioc.Container) (*seal.KeyRing, error) {
		d := &deps{c: c}
		cfg := need[Config](d)
		if d.err != nil {
			return nil, d.err
		}
		return token.ParseKeys(cfg.SigningKeys)
	})
	c.Provide(func(c *ioc.Container) (*token.Issuer, error) {
		d := &deps{c: c}
		cfg := need[Config](d)
		keys := need[*seal.KeyRing](d)
		clk := need[clock.Clock](d)
		if d.err != nil {
			return nil, d.err
		}
		return token.NewIssuer(cfg.Issuer, keys, cfg.AccessTokenTTL, clk)
	})
	c.Provide(func(c *ioc.Container) (sessionbus.CommandBus, error) {
		d := &deps{c: c}
		cfg := need[Config](d)
		users := need[*persistence.UserRepository](d)
		sessions := need[*persistence.SessionRepository](d)
		hasher := need[*password.Argon2Hasher](d)
		issuer := need[*token.Issuer](d)
		clk := need[clock.Clock](d)
		logger := need[*slog.Logger](d)
		if d.err != nil {
			return sessionbus.CommandBus{}, d.err
		}
		policy := session.Policy{Idle: cfg.RefreshTokenTTL, Lifetime: cfg.SessionTTL}
		return sessionbus.CommandBus{
			Login:   usecase.LogCommand("session.login", command.NewLoginHandler(users, sessions, hasher, issuer, policy, clk), logger),
			Refresh: usecase.LogCommand("session.refresh", command.NewRefreshHandler(users, sessions, issuer, policy, clk), logger),
			Logout:  usecase.LogCommand("session.logout", command.NewLogoutHandler(sessions, clk), logger),
		}, nil
	})
}
