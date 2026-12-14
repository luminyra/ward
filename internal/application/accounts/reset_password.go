package accounts

import (
	"context"
	"uuid"

	"github.com/luminyra/ward/internal/domain/activity"
	"github.com/luminyra/ward/internal/domain/user"
)

// PasswordReset sets a new password with the token from a reset link.
type PasswordReset struct {
	AppID    uuid.UUID
	Token    string
	Password string
}

// ResetPassword applies a PasswordReset. It fails with user.ErrInvalidLinkToken for an unknown, used or expired
// token, or one from another app, and with a validation error for a weak
// password, which leaves the token usable. Success verifies the address,
// since the link reached its inbox, ends the user's sessions, voids their
// other links and mails a notice.
//
// The password is checked and hashed before the transaction, so the slow
// hash holds no database connection or lock; the transaction then takes
// the token, which a concurrent reset may have used meanwhile.
func (s *Service) ResetPassword(ctx context.Context, r PasswordReset) error {
	found, err := s.peek(ctx, r.AppID, r.Token, user.ResetPassword)
	if err != nil {
		return err
	}
	password, err := user.NewPassword(r.Password, found.Email())
	if err != nil {
		return err
	}
	if err := s.unexposed(ctx, password); err != nil {
		return err
	}
	hash, err := s.Hasher.Hash(ctx, password.Plain())
	if err != nil {
		return err
	}
	return s.Tx.Tx(ctx, func(ctx context.Context) error {
		found, _, err := s.redeem(ctx, r.AppID, r.Token, user.ResetPassword)
		if err != nil {
			return err
		}
		id := found.ID()
		var changed *user.User
		err = s.Users.Update(ctx, id, func(u *user.User) error {
			if err := u.ChangePassword(hash); err != nil {
				return err
			}
			u.VerifyEmail(s.Clock.Now())
			changed = u
			return nil
		})
		if err != nil {
			return err
		}
		if err := s.revoke(ctx, id, uuid.UUID{}); err != nil {
			return err
		}
		if err := s.record(ctx, id, activity.PasswordReset); err != nil {
			return err
		}
		a, err := s.Apps.Get(ctx, r.AppID)
		if err != nil {
			return err
		}
		return s.Mailer.Send(ctx, Mail{Template: PasswordChangedMail, To: changed.Email().String(), AppID: a.ID(), AppName: a.Name()})
	})
}
