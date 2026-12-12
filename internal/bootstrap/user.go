package bootstrap

import (
	"log/slog"

	"github.com/luminyra/cask"
	"github.com/luminyra/ioc"
	"github.com/luminyra/ward/internal/adapter/mail"
	"github.com/luminyra/ward/internal/adapter/password"
	"github.com/luminyra/ward/internal/adapter/persistence"
	userbus "github.com/luminyra/ward/internal/application/user"
	"github.com/luminyra/ward/internal/application/user/command"
	"github.com/luminyra/ward/internal/pkg/clock"
	"github.com/luminyra/ward/internal/pkg/usecase"
)

func registerUser(c *ioc.Container) {
	c.Provide(func(*ioc.Container) (*password.Argon2Hasher, error) {
		return password.NewArgon2Hasher(), nil
	})
	c.Provide(func(c *ioc.Container) (*persistence.UserRepository, error) {
		d := &deps{c: c}
		db := need[*cask.DB](d)
		if d.err != nil {
			return nil, d.err
		}
		return persistence.NewUserRepository(db), nil
	})
	c.Provide(func(c *ioc.Container) (*persistence.UserTokenRepository, error) {
		d := &deps{c: c}
		db := need[*cask.DB](d)
		if d.err != nil {
			return nil, d.err
		}
		return persistence.NewUserTokenRepository(db), nil
	})
	c.Provide(func(c *ioc.Container) (userbus.CommandBus, error) {
		d := &deps{c: c}
		users := need[*persistence.UserRepository](d)
		hasher := need[*password.Argon2Hasher](d)
		m := command.Mailing{
			Apps:   need[*persistence.AppRepository](d),
			Tokens: need[*persistence.UserTokenRepository](d),
			Mailer: need[*mail.Outbox](d),
			Tx:     need[*persistence.Transactor](d),
			Clock:  need[clock.Clock](d),
		}
		sessions := need[*persistence.SessionRepository](d)
		logger := need[*slog.Logger](d)
		if d.err != nil {
			return userbus.CommandBus{}, d.err
		}
		return userbus.CommandBus{
			Register:                usecase.LogCommand("user.register", command.NewRegisterHandler(users, hasher, m), logger),
			VerifyEmail:             usecase.LogCommand("user.verify_email", command.NewVerifyEmailHandler(users, m), logger),
			ResendVerificationEmail: usecase.LogCommand("user.resend_verification_email", command.NewResendVerificationEmailHandler(users, m), logger),
			RequestPasswordReset:    usecase.LogCommand("user.request_password_reset", command.NewRequestPasswordResetHandler(users, m), logger),
			ResetPassword:           usecase.LogCommand("user.reset_password", command.NewResetPasswordHandler(users, hasher, sessions, m), logger),
		}, nil
	})
}
