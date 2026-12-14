package accounts

import (
	"context"
	"uuid"

	"github.com/luminyra/ward/internal/domain/user"
)

// RequestPasswordReset mails a password reset link. It succeeds without
// mail for unknown and disabled accounts, so the
// response reveals nothing. The new link replaces earlier ones.
func (s *Service) RequestPasswordReset(ctx context.Context, appID uuid.UUID, email string) error {
	return s.mailUser(ctx, appID, email, user.ResetPassword, (*user.User).CanSignIn)
}
