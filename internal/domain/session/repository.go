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
	// when fn succeeds, and also when it returns ErrInvalidToken, so that a
	// session ended for token reuse stays ended. Any other error of fn
	// changes nothing. When the session rotated, every token that was current is
	// recorded as replaced. Concurrent updates of one session apply one
	// after another. fn runs inside the update and receives its context:
	// anything fn reads through it joins the update rather than waiting for
	// a second database connection. It returns ErrInvalidToken when no
	// session issued the token.
	UpdateByToken(ctx context.Context, digest token.Digest, fn func(ctx context.Context, s *Session, presented Presented) error) error
	// Update loads the session with the ID, ended or not, applies fn, and
	// saves the result when fn succeeds. Concurrent updates of one session
	// apply one after another, and fn runs inside the update, like that of
	// UpdateByToken. It returns ErrNotFound for an unknown ID.
	Update(ctx context.Context, id uuid.UUID, fn func(ctx context.Context, s *Session) error) error
	// Get returns the session with the ID, ended or not, or ErrNotFound.
	Get(ctx context.Context, id uuid.UUID) (*Session, error)
	// OpenOfUser returns the sessions of the user that are Open at now,
	// oldest first.
	OpenOfUser(ctx context.Context, userID uuid.UUID, now time.Time) ([]*Session, error)
	// End ends the user's session for the reason and returns it, or returns
	// ErrNotFound when the user has no such session that is Open at now.
	End(ctx context.Context, userID, id uuid.UUID, now time.Time, reason EndReason) (*Session, error)
	// EndAllOfUser ends for the reason every session of the user that is
	// Open at now but keep, which may be zero to keep none, and returns
	// them.
	EndAllOfUser(ctx context.Context, userID, keep uuid.UUID, now time.Time, reason EndReason) ([]*Session, error)
	// DropPushToken clears the provider's token from every session of the
	// app that holds it but except, which may be zero.
	DropPushToken(ctx context.Context, appID uuid.UUID, p PushTarget, except uuid.UUID) error
}
