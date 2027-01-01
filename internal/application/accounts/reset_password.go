package accounts

import (
	"context"
	"uuid"

	"github.com/luminyra/veto"
	"github.com/luminyra/ward/internal/domain/activity"
	"github.com/luminyra/ward/internal/domain/session"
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
// other links and mails a notice. A token given for a temporary password came
// with no mail, so it verifies nothing, and the new password must differ.
//
// The password is checked and hashed before the transaction, so the slow
// hash holds no database connection or lock; the transaction then takes
// the token, which a concurrent reset may have used meanwhile.
func (s *Service) ResetPassword(ctx context.Context, r PasswordReset) error {
	a, err := s.Apps.Get(ctx, r.AppID)
	if err != nil {
		return err
	}
	found, err := s.peek(ctx, a, r.Token, user.ResetPassword)
	if err != nil {
		return err
	}
	password, err := s.newPassword(ctx, a, "password", r.Password, identifiers(found)...)
	if err != nil {
		return err
	}
	if found.PasswordTemporary() {
		same, _, err := s.Hasher.Verify(ctx, password.Plain(), found.PasswordHash())
		if err != nil {
			return err
		}
		if err := veto.Field("password", password.Plain(), veto.NewRule("SAME_PASSWORD", "must differ from the temporary password",
			func(string) bool { return !same })); err != nil {
			return err
		}
	}
	hash, err := s.Hasher.Hash(ctx, password.Plain())
	if err != nil {
		return err
	}
	return s.Tx.Tx(ctx, func(ctx context.Context) error {
		found, _, err := s.redeem(ctx, a, r.Token, user.ResetPassword)
		if err != nil {
			return err
		}
		id := found.ID()
		err = s.Users.Update(ctx, id, func(u *user.User) error {
			given := u.PasswordTemporary()
			if err := u.ChangePassword(hash); err != nil {
				return err
			}
			if !given {
				u.VerifyEmail(s.Clock.Now())
			}
			return nil
		})
		if err != nil {
			return err
		}
		if err := s.revoke(ctx, id, uuid.UUID{}, session.PasswordReset); err != nil {
			return err
		}
		if err := s.record(ctx, id, activity.PasswordReset); err != nil {
			return err
		}
		return s.notify(ctx, a, PasswordChangedMail, found.Email())
	})
}
