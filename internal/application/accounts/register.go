package accounts

import (
	"context"
	"errors"
	"uuid"

	"github.com/luminyra/veto"
	"github.com/luminyra/ward/internal/domain/activity"
	"github.com/luminyra/ward/internal/domain/user"
)

// Registration signs up an end user in an app.
type Registration struct {
	AppID       uuid.UUID
	Email       string
	Password    string
	DisplayName string
}

// Register signs a user up. It reports every invalid field at once, then hashes the password,
// stores the user and mails a verification link. A duplicate address
// succeeds the same way after the same hashing work, and its owner gets a
// notice instead, so that neither the response nor its timing reveals
// which addresses are registered.
func (s *Service) Register(ctx context.Context, r Registration) error {
	email, emailErr := user.ParseEmail(r.Email)
	password, passwordErr := user.NewPassword(r.Password, email)
	if err := veto.All(emailErr, passwordErr); err != nil {
		return err
	}
	if err := s.Throttle.Allow(ctx, r.AppID, email); err != nil {
		return err
	}
	if err := s.unexposed(ctx, password); err != nil {
		return err
	}
	hash, err := s.Hasher.Hash(ctx, password.Plain())
	if err != nil {
		return err
	}
	a, err := s.Apps.Get(ctx, r.AppID)
	if err != nil {
		return err
	}
	err = s.Tx.Tx(ctx, func(ctx context.Context) error {
		u, err := user.Register(uuid.NewV7(), r.AppID, email, r.DisplayName, hash, s.Clock.Now())
		if err != nil {
			return err
		}
		if err := s.Users.Add(ctx, u); err != nil {
			return err
		}
		if err := s.record(ctx, u.ID(), activity.Registered); err != nil {
			return err
		}
		return s.sendToken(ctx, a, u, user.VerifyEmail)
	})
	if errors.Is(err, user.ErrEmailTaken) {
		err = s.Mailer.Send(ctx, Mail{Template: AccountExistsMail, To: email.String(), AppID: a.ID(), AppName: a.Name()})
	}
	return err
}
