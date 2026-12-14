package accounts

import (
	"context"
	"uuid"

	"github.com/luminyra/ward/internal/domain/user"
)

// ResendVerificationEmail mails a new verification link. It succeeds
// without mail for unknown, verified and disabled
// accounts, so the response reveals nothing. The new link replaces earlier
// ones.
func (s *Service) ResendVerificationEmail(ctx context.Context, appID uuid.UUID, email string) error {
	return s.mailUser(ctx, appID, email, user.VerifyEmail, func(u *user.User) bool {
		return u.CanSignIn() && !u.EmailVerified()
	})
}
