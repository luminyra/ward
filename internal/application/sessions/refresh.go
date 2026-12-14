package sessions

import (
	"context"
	"errors"
	"uuid"

	"github.com/luminyra/ward/internal/domain/activity"
	"github.com/luminyra/ward/internal/domain/session"
	"github.com/luminyra/ward/internal/domain/user"
	"github.com/luminyra/ward/pkg/token"
)

// Refresh exchanges an app's refresh token for new tokens. It fails with
// session.ErrInvalidToken for every refresh token it does not accept. A user who was disabled or deleted loses the session.
// A token replaced within the policy's reuse grace is accepted; see
// session.Session.Refresh.
func (s *Service) Refresh(ctx context.Context, appID uuid.UUID, refreshToken string) (Tokens, error) {
	if refreshToken == "" {
		return Tokens{}, session.ErrInvalidToken
	}
	digest := token.Hash(refreshToken)
	now := s.Clock.Now()
	var (
		current *session.Session
		u       *user.User
		refresh string
	)
	// The user is read in the session's transaction, so a refresh holds one
	// database connection, never one while it waits for another.
	err := s.Sessions.UpdateByToken(ctx, digest, func(ctx context.Context, found *session.Session, presented session.Presented) error {
		current = found
		var err error
		open := found.EndedAt() == nil
		if refresh, err = found.Refresh(appID, presented, now, s.Policy); err != nil {
			// Refresh ends a session only for a reused token.
			if open && found.EndedAt() != nil {
				if err := s.record(ctx, found.UserID(), activity.TokenReused); err != nil {
					return err
				}
			}
			return err
		}
		found.Seen(activity.ClientFrom(ctx), now)
		u, err = s.Users.Get(ctx, found.UserID())
		if errors.Is(err, user.ErrNotFound) || (err == nil && !u.CanSignIn()) {
			found.End(now)
			return session.ErrInvalidToken
		}
		return err
	})
	if err != nil {
		return Tokens{}, err
	}
	return s.tokens(ctx, current, u, refresh)
}
