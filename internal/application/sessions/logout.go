package sessions

import (
	"context"
	"errors"
	"uuid"

	"github.com/luminyra/seal"
	"github.com/luminyra/ward/internal/domain/activity"
	"github.com/luminyra/ward/internal/domain/session"
)

// Logout ends the session of an app's refresh token. It succeeds for
// unknown and ended sessions: the client is signed out
// either way. It leaves sessions of other apps alone.
func (s *Service) Logout(ctx context.Context, appID uuid.UUID, refreshToken string) error {
	if refreshToken == "" {
		return nil
	}
	err := s.Sessions.UpdateByToken(ctx, seal.HashOpaqueToken(refreshToken), func(ctx context.Context, found *session.Session, _ session.Presented) error {
		if found.AppID() != appID || found.EndedAt() != nil {
			return nil
		}
		found.End(s.Clock.Now(), session.Logout)
		return s.record(ctx, found.UserID(), activity.SignedOut)
	})
	if errors.Is(err, session.ErrInvalidToken) {
		return nil
	}
	return err
}
