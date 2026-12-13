package session

import (
	"context"
	"time"
	"uuid"

	"github.com/luminyra/ward/pkg/token"
)

// Repository stores sessions with every refresh token they issued.
type Repository interface {
	Add(ctx context.Context, s *Session) error
	// UpdateByToken loads the session that issued the token, current or
	// earlier, with the token's state, applies fn, and saves the result
	// even when fn fails, so that a session ended for token reuse stays
	// ended. When the session rotated, every token that was current is
	// recorded as replaced. Concurrent updates of one session apply one
	// after another. fn runs inside the update and receives its context:
	// anything fn reads through it joins the update rather than waiting for
	// a second database connection. It returns ErrInvalidToken when no
	// session issued the token.
	UpdateByToken(ctx context.Context, digest token.Digest, fn func(ctx context.Context, s *Session, presented Presented) error) error
	// EndAllOfUser ends every open session of the user.
	EndAllOfUser(ctx context.Context, userID uuid.UUID, now time.Time) error
}
