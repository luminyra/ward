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
	// EndAllOfDeleted ends every session not yet ended of a user who is
	// about to be deleted, and returns them: those Open at now as
	// UserDeleted, and those whose refresh token expired before it as
	// Expired, at that time.
	EndAllOfDeleted(ctx context.Context, userID uuid.UUID, now time.Time) ([]*Session, error)
}

// PushRepository stores where push notifications reach the devices of
// sessions: at most one token of a provider for a session, and one session
// for a token in an app.
type PushRepository interface {
	// Put registers the token for the session, replacing the one it had of
	// the provider, and taking it from whichever session of the app held it.
	Put(ctx context.Context, appID uuid.UUID, r PushRegistration) error
	// Remove forgets the session's token of the provider, or all of its
	// tokens when the provider is empty.
	Remove(ctx context.Context, sessionID uuid.UUID, provider PushProvider) error
	// Drop forgets the token, whichever session of the app holds it.
	Drop(ctx context.Context, appID uuid.UUID, provider PushProvider, token string) error
	// OfUser returns the registrations of the user's sessions that are Open
	// at now, the oldest session first and each one's by provider.
	OfUser(ctx context.Context, userID uuid.UUID, now time.Time) ([]PushRegistration, error)
}
