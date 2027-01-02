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
// either way. It leaves sessions of other apps and of registered clients alone.
func (s *Service) Logout(ctx context.Context, appID uuid.UUID, refreshToken string) error {
	return s.logout(ctx, refreshToken, func(found *session.Session) bool {
		return found.AppID() == appID && found.ClientID() == (uuid.UUID{})
	})
}

// LogoutClient ends the session of a registered client's refresh token, as
// Logout does for an app, and leaves every other one alone.
func (s *Service) LogoutClient(ctx context.Context, clientID uuid.UUID, refreshToken string) error {
	return s.logout(ctx, refreshToken, func(found *session.Session) bool {
		return clientID != (uuid.UUID{}) && found.ClientID() == clientID
	})
}

func (s *Service) logout(ctx context.Context, refreshToken string, owns func(*session.Session) bool) error {
	if refreshToken == "" {
		return nil
	}
	err := s.Sessions.UpdateByToken(ctx, seal.HashOpaqueToken(refreshToken), func(ctx context.Context, found *session.Session, _ session.Presented) error {
		if !owns(found) || found.EndedAt() != nil {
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
