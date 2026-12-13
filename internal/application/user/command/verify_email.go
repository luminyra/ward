package command

import (
	"context"
	"uuid"

	"github.com/luminyra/ward/internal/domain/user"
)

// VerifyEmailCommand confirms an address with the token from a
// verification link.
type VerifyEmailCommand struct {
	AppID uuid.UUID
	Token string
}

// VerifyEmailHandler runs VerifyEmailCommand.
type VerifyEmailHandler struct {
	Mailing
	users user.Repository
}

// NewVerifyEmailHandler returns a VerifyEmailHandler.
func NewVerifyEmailHandler(users user.Repository, m Mailing) *VerifyEmailHandler {
	return &VerifyEmailHandler{Mailing: m, users: users}
}

// Handle fails with user.ErrInvalidLinkToken for an unknown, used or expired
// token, or one from another app.
func (h *VerifyEmailHandler) Handle(ctx context.Context, cmd VerifyEmailCommand) error {
	return h.transactor.Tx(ctx, func(ctx context.Context) error {
		id, err := h.redeem(ctx, h.users, cmd.AppID, cmd.Token, user.VerifyEmail)
		if err != nil {
			return err
		}
		return h.users.Update(ctx, id, func(u *user.User) error {
			u.VerifyEmail(h.clock.Now())
			return nil
		})
	})
}
