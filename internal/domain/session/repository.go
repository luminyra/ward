package session

import (
	"context"
	"crypto/sha256"
	"time"
	"uuid"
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
	UpdateByToken(ctx context.Context, digest [sha256.Size]byte, fn func(ctx context.Context, s *Session, presented Presented) error) error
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
	// MoveSignOn makes the user's sessions that were started from the sign-on
	// from count as started from to.
	MoveSignOn(ctx context.Context, userID, from, to uuid.UUID) error
	// EndSignOn ends for the reason the user's sign-on and every session
	// started from it that is Open at now, and returns them.
	EndSignOn(ctx context.Context, userID, signOnID uuid.UUID, now time.Time, reason EndReason) ([]*Session, error)
	// EndAllOfDeleted ends every session not yet ended of a user who is
	// about to be deleted, and returns them: those Open at now as
	// UserDeleted, and those whose refresh token expired before it as
	// Expired, at that time.
	EndAllOfDeleted(ctx context.Context, userID uuid.UUID, now time.Time) ([]*Session, error)
}

// PushChange is an open session whose push tokens a call changed.
type PushChange struct {
	AppID, UserID, SessionID uuid.UUID
	// Providers are those it has a token of since, in order of name.
	Providers []PushProvider
}

// PushRepository stores where push notifications reach the devices of
// sessions: at most one token of a provider for a session, and one session
// for a token in an app.
//
// Its changes return the sessions whose tokens they changed, among those
// that are Open. Registering a token that a session already holds, or
// forgetting one that no session holds, changes nothing.
type PushRepository interface {
	// Put registers the token for the session at r.SetAt, replacing the one
	// it had of the provider, and taking it from whichever session of the app
	// held it.
	Put(ctx context.Context, appID uuid.UUID, r PushRegistration) ([]PushChange, error)
	// Remove forgets the session's token of the provider, or all of its
	// tokens when the provider is empty.
	Remove(ctx context.Context, sessionID uuid.UUID, provider PushProvider, now time.Time) ([]PushChange, error)
	// Drop forgets the token, whichever session of the app holds it.
	Drop(ctx context.Context, appID uuid.UUID, provider PushProvider, token string, now time.Time) ([]PushChange, error)
	// OfUser returns the registrations of the user's sessions that are Open
	// at now, the oldest session first and each one's by provider.
	OfUser(ctx context.Context, userID uuid.UUID, now time.Time) ([]PushRegistration, error)
}
