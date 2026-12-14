package accounts

import (
	"context"
	"uuid"

	"github.com/luminyra/ward/internal/domain/activity"
	"github.com/luminyra/ward/internal/domain/user"
)

// VerifyEmail confirms an address with the token from a verification link.
// It fails with user.ErrInvalidLinkToken for an unknown, used or expired
// token, or one from an app of another pool.
func (s *Service) VerifyEmail(ctx context.Context, appID uuid.UUID, token string) error {
	a, err := s.Apps.Get(ctx, appID)
	if err != nil {
		return err
	}
	return s.Tx.Tx(ctx, func(ctx context.Context) error {
		found, _, err := s.redeem(ctx, a, token, user.VerifyEmail)
		if err != nil {
			return err
		}
		err = s.Users.Update(ctx, found.ID(), func(u *user.User) error {
			u.VerifyEmail(s.Clock.Now())
			return nil
		})
		if err != nil {
			return err
		}
		return s.record(ctx, found.ID(), activity.EmailVerified)
	})
}
