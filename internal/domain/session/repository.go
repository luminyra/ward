package session

import (
	"context"
	"time"
	"uuid"

	"github.com/luminyra/ward/internal/pkg/token"
)

// Repository stores sessions with every refresh token they issued.
type Repository interface {
	Add(ctx context.Context, s *Session) error
	// UpdateByToken loads the session that issued the token, current or
	// earlier, applies fn, and saves the result even when fn fails, so that
	// a session ended for token reuse stays ended. Concurrent updates of
	// one session apply one after another. It returns ErrInvalidToken when
	// no session issued the token.
	UpdateByToken(ctx context.Context, digest token.Digest, fn func(s *Session) error) error
	// EndAllOfUser ends every open session of the user.
	EndAllOfUser(ctx context.Context, userID uuid.UUID, now time.Time) error
}
