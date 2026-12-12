package command

import (
	"context"
	"uuid"

	"github.com/luminyra/ward/internal/application/user/port"
	"github.com/luminyra/ward/internal/domain/user"
)

// RequestPasswordResetCommand mails a password reset link.
type RequestPasswordResetCommand struct {
	AppID uuid.UUID
	Email string
}

type RequestPasswordResetHandler struct {
	Mailing
	users user.Repository
}

func NewRequestPasswordResetHandler(users user.Repository, m Mailing) *RequestPasswordResetHandler {
	return &RequestPasswordResetHandler{Mailing: m, users: users}
}

// Handle succeeds without mail for unknown and disabled accounts, so the
// response reveals nothing. The new link replaces earlier ones.
func (h *RequestPasswordResetHandler) Handle(ctx context.Context, cmd RequestPasswordResetCommand) (struct{}, error) {
	return struct{}{}, h.mailUser(ctx, h.users, cmd.AppID, cmd.Email, user.ResetPassword, (*user.User).CanSignIn)
}

// ResetPasswordCommand sets a new password with the token from a reset
// link.
type ResetPasswordCommand struct {
	AppID    uuid.UUID
	Token    string
	Password string
}

type ResetPasswordHandler struct {
	Mailing
	users    user.Repository
	hasher   port.PasswordHasher
	sessions port.Sessions
}

func NewResetPasswordHandler(users user.Repository, hasher port.PasswordHasher, sessions port.Sessions, m Mailing) *ResetPasswordHandler {
	return &ResetPasswordHandler{Mailing: m, users: users, hasher: hasher, sessions: sessions}
}

// Handle fails with user.ErrInvalidToken for an unknown, used or expired
// token, or one from another app, and with a validation error for a weak
// password, which leaves the token usable. Success verifies the address,
// since the link reached its inbox, ends the user's sessions and mails a
// notice.
func (h *ResetPasswordHandler) Handle(ctx context.Context, cmd ResetPasswordCommand) (struct{}, error) {
	return struct{}{}, h.Tx.InTx(ctx, func(ctx context.Context) error {
		id, err := h.redeem(ctx, h.users, cmd.AppID, cmd.Token, user.ResetPassword)
		if err != nil {
			return err
		}
		var changed *user.User
		err = h.users.Update(ctx, id, func(u *user.User) error {
			password, err := user.NewPassword(cmd.Password, u.Email())
			if err != nil {
				return err
			}
			hash, err := h.hasher.Hash(ctx, password.Plain())
			if err != nil {
				return err
			}
			if err := u.ChangePassword(hash); err != nil {
				return err
			}
			u.VerifyEmail(h.Clock.Now())
			changed = u
			return nil
		})
		if err != nil {
			return err
		}
		if err := h.sessions.EndAllOfUser(ctx, id, h.Clock.Now()); err != nil {
			return err
		}
		a, err := h.Apps.Get(ctx, cmd.AppID)
		if err != nil {
			return err
		}
		return h.Mailer.Send(ctx, port.Mail{Template: port.PasswordChangedMail, To: changed.Email().String(), AppName: a.Name()})
	})
}
