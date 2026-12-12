package session

import (
	"errors"
	"time"
	"uuid"

	"github.com/luminyra/ward/internal/pkg/token"
)

var (
	// ErrInvalidToken reports a refresh token that is unknown, expired,
	// already used, or belongs to an ended session or to another app.
	ErrInvalidToken = errors.New("session: invalid refresh token")
	// ErrInvalidCredentials reports a failed sign-in. It does not say
	// whether the address, the password or the account was at fault.
	ErrInvalidCredentials = errors.New("session: invalid credentials")
)

// Policy bounds how long sessions last.
type Policy struct {
	// Idle is how long a refresh token stays valid. Each refresh starts it
	// again.
	Idle time.Duration
	// Lifetime is how long a session lasts however often it is refreshed.
	Lifetime time.Duration
}

// Session is the aggregate root.
type Session struct {
	id        uuid.UUID
	appID     uuid.UUID
	userID    uuid.UUID
	createdAt time.Time
	expiresAt time.Time
	endedAt   *time.Time
	// The current refresh token. Earlier tokens of the session are kept by
	// the repository so that their reuse can be detected.
	token          token.Digest
	tokenExpiresAt time.Time
}

// Start opens a session and returns it with its first refresh token.
func Start(id, appID, userID uuid.UUID, now time.Time, p Policy) (*Session, string) {
	s := &Session{id: id, appID: appID, userID: userID, createdAt: now, expiresAt: now.Add(p.Lifetime)}
	return s, s.issue(now, p)
}

// Restore rebuilds a stored session. Only repositories call it.
func Restore(id, appID, userID uuid.UUID, createdAt, expiresAt time.Time, endedAt *time.Time, current token.Digest, tokenExpiresAt time.Time) *Session {
	return &Session{
		id: id, appID: appID, userID: userID, createdAt: createdAt, expiresAt: expiresAt,
		endedAt: endedAt, token: current, tokenExpiresAt: tokenExpiresAt,
	}
}

func (s *Session) issue(now time.Time, p Policy) string {
	plain, digest := token.New()
	s.token = digest
	s.tokenExpiresAt = now.Add(p.Idle)
	if s.tokenExpiresAt.After(s.expiresAt) {
		s.tokenExpiresAt = s.expiresAt
	}
	return plain
}

// Refresh replaces the refresh token presented by an app. A token that
// was already replaced means it leaked, or the client raced itself: either
// way the session ends, and Refresh reports ErrInvalidToken.
func (s *Session) Refresh(appID uuid.UUID, presented token.Digest, now time.Time, p Policy) (string, error) {
	switch {
	case appID != s.appID || s.endedAt != nil:
		return "", ErrInvalidToken
	case presented != s.token:
		s.End(now)
		return "", ErrInvalidToken
	case !now.Before(s.tokenExpiresAt):
		return "", ErrInvalidToken
	}
	return s.issue(now, p), nil
}

// End signs the session out. Ending an ended session keeps the first time.
func (s *Session) End(now time.Time) {
	if s.endedAt == nil {
		s.endedAt = &now
	}
}

func (s *Session) ID() uuid.UUID             { return s.id }
func (s *Session) AppID() uuid.UUID          { return s.appID }
func (s *Session) UserID() uuid.UUID         { return s.userID }
func (s *Session) CreatedAt() time.Time      { return s.createdAt }
func (s *Session) ExpiresAt() time.Time      { return s.expiresAt }
func (s *Session) EndedAt() *time.Time       { return s.endedAt }
func (s *Session) Token() token.Digest       { return s.token }
func (s *Session) TokenExpiresAt() time.Time { return s.tokenExpiresAt }
