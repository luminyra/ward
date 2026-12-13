package command

import (
	"context"
	"uuid"

	"github.com/luminyra/ward/internal/domain/user"
)

// RequestPasswordResetCommand mails a password reset link.
type RequestPasswordResetCommand struct {
	AppID uuid.UUID
	Email string
}

// RequestPasswordResetHandler runs RequestPasswordResetCommand.
type RequestPasswordResetHandler struct {
	Mailing
	users user.Repository
}

// NewRequestPasswordResetHandler returns a RequestPasswordResetHandler.
func NewRequestPasswordResetHandler(users user.Repository, m Mailing) *RequestPasswordResetHandler {
	return &RequestPasswordResetHandler{Mailing: m, users: users}
}

// Handle succeeds without mail for unknown and disabled accounts, so the
// response reveals nothing. The new link replaces earlier ones.
func (h *RequestPasswordResetHandler) Handle(ctx context.Context, cmd RequestPasswordResetCommand) error {
	return h.mailUser(ctx, h.users, cmd.AppID, cmd.Email, user.ResetPassword, (*user.User).CanSignIn)
}
