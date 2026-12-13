package command

import (
	"context"
	"uuid"

	"github.com/luminyra/ward/internal/domain/user"
)

// ResendVerificationEmailCommand mails a new verification link.
type ResendVerificationEmailCommand struct {
	AppID uuid.UUID
	Email string
}

// ResendVerificationEmailHandler runs ResendVerificationEmailCommand.
type ResendVerificationEmailHandler struct {
	Mailing
	users user.Repository
}

// NewResendVerificationEmailHandler returns a ResendVerificationEmailHandler.
func NewResendVerificationEmailHandler(users user.Repository, m Mailing) *ResendVerificationEmailHandler {
	return &ResendVerificationEmailHandler{Mailing: m, users: users}
}

// Handle succeeds without mail for unknown, verified and disabled
// accounts, so the response reveals nothing. The new link replaces earlier
// ones.
func (h *ResendVerificationEmailHandler) Handle(ctx context.Context, cmd ResendVerificationEmailCommand) error {
	return h.mailUser(ctx, h.users, cmd.AppID, cmd.Email, user.VerifyEmail, func(u *user.User) bool {
		return u.CanSignIn() && !u.EmailVerified()
	})
}
