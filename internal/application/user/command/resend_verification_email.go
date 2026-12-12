package command

import (
	"context"
	"errors"
	"uuid"

	"github.com/luminyra/ward/internal/domain/user"
)

// ResendVerificationEmailCommand mails a new verification link.
type ResendVerificationEmailCommand struct {
	AppID uuid.UUID
	Email string
}

type ResendVerificationEmailHandler struct {
	Mailing
	users user.Repository
}

func NewResendVerificationEmailHandler(users user.Repository, m Mailing) *ResendVerificationEmailHandler {
	return &ResendVerificationEmailHandler{Mailing: m, users: users}
}

// Handle succeeds without mail for unknown, verified and disabled
// accounts, so the response reveals nothing. The new link replaces earlier
// ones.
func (h *ResendVerificationEmailHandler) Handle(ctx context.Context, cmd ResendVerificationEmailCommand) (struct{}, error) {
	return struct{}{}, h.mailUser(ctx, h.users, cmd.AppID, cmd.Email, user.VerifyEmail, func(u *user.User) bool {
		return u.CanSignIn() && !u.EmailVerified()
	})
}

// mailUser sends a token for purpose to the app's user with the address
// when want accepts the user. Unknown addresses succeed silently.
func (m Mailing) mailUser(ctx context.Context, users user.Repository, appID uuid.UUID, address string,
	purpose user.Purpose, want func(*user.User) bool) error {
	email, err := user.ParseEmail(address)
	if err != nil {
		return err
	}
	u, err := users.FindByEmail(ctx, appID, email)
	if errors.Is(err, user.ErrNotFound) {
		return nil
	}
	if err != nil || !want(u) {
		return err
	}
	a, err := m.Apps.Get(ctx, appID)
	if err != nil {
		return err
	}
	return m.Tx.InTx(ctx, func(ctx context.Context) error { return m.sendToken(ctx, a, u, purpose) })
}
