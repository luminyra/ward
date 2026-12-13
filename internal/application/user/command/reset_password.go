package command

import (
	"context"
	"time"
	"uuid"

	"github.com/luminyra/ward/internal/domain/user"
)

// Sessions ends the sessions of a user whose password changed.
type Sessions interface {
	EndAllOfUser(ctx context.Context, userID uuid.UUID, now time.Time) error
}

// ResetPasswordCommand sets a new password with the token from a reset
// link.
type ResetPasswordCommand struct {
	AppID    uuid.UUID
	Token    string
	Password string
}

// ResetPasswordHandler runs ResetPasswordCommand.
type ResetPasswordHandler struct {
	Mailing
	users    user.Repository
	hasher   PasswordHasher
	sessions Sessions
}

// NewResetPasswordHandler returns a ResetPasswordHandler.
func NewResetPasswordHandler(users user.Repository, hasher PasswordHasher, sessions Sessions, m Mailing) *ResetPasswordHandler {
	return &ResetPasswordHandler{Mailing: m, users: users, hasher: hasher, sessions: sessions}
}

// Handle fails with user.ErrInvalidLinkToken for an unknown, used or expired
// token, or one from another app, and with a validation error for a weak
// password, which leaves the token usable. Success verifies the address,
// since the link reached its inbox, ends the user's sessions and mails a
// notice.
//
// The password is checked and hashed before the transaction, so the slow
// hash holds no database connection or lock; the transaction then takes
// the token, which a concurrent reset may have used meanwhile.
func (h *ResetPasswordHandler) Handle(ctx context.Context, cmd ResetPasswordCommand) error {
	found, err := h.peek(ctx, h.users, cmd.AppID, cmd.Token, user.ResetPassword)
	if err != nil {
		return err
	}
	password, err := user.NewPassword(cmd.Password, found.Email())
	if err != nil {
		return err
	}
	hash, err := h.hasher.Hash(ctx, password.Plain())
	if err != nil {
		return err
	}
	return h.transactor.Tx(ctx, func(ctx context.Context) error {
		id, err := h.redeem(ctx, h.users, cmd.AppID, cmd.Token, user.ResetPassword)
		if err != nil {
			return err
		}
		var changed *user.User
		err = h.users.Update(ctx, id, func(u *user.User) error {
			if err := u.ChangePassword(hash); err != nil {
				return err
			}
			u.VerifyEmail(h.clock.Now())
			changed = u
			return nil
		})
		if err != nil {
			return err
		}
		if err := h.sessions.EndAllOfUser(ctx, id, h.clock.Now()); err != nil {
			return err
		}
		a, err := h.apps.Get(ctx, cmd.AppID)
		if err != nil {
			return err
		}
		return h.mailer.Send(ctx, Mail{Template: PasswordChangedMail, To: changed.Email().String(), AppName: a.Name()})
	})
}
