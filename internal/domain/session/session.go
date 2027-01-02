package session

import (
	"crypto/sha256"
	"time"
	"uuid"

	"github.com/luminyra/seal"
	"github.com/luminyra/ward/internal/domain/activity"
)

// Policy bounds how long sessions last.
type Policy struct {
	// Idle is how long a refresh token stays valid. Each refresh starts it
	// again.
	Idle time.Duration
	// Lifetime is how long a session lasts however often it is refreshed.
	Lifetime time.Duration
	// ReuseGrace is how long a replaced refresh token may still be
	// exchanged, once or more, for a new one; see Session.Refresh. Zero
	// treats any reuse as a leak.
	ReuseGrace time.Duration
	// Shortens makes Lifetime hold for the sessions that started under a
	// longer one too, from the next time they are refreshed. It never makes
	// one last longer.
	Shortens bool
}

// Identity is who an access token speaks for.
type Identity struct {
	AppID     uuid.UUID
	UserID    uuid.UUID
	SessionID uuid.UUID
	// OrgID is the organization the token was issued in, zero outside one.
	OrgID uuid.UUID
}

// Presented is a refresh token as the repository found it.
type Presented struct {
	Digest [sha256.Size]byte
	// ReplacedAt is when the token stopped being current, or nil while it
	// is current.
	ReplacedAt *time.Time
}

// Session is the aggregate root.
type Session struct {
	id        uuid.UUID
	appID     uuid.UUID
	userID    uuid.UUID
	createdAt time.Time
	expiresAt time.Time
	endedAt   *time.Time
	// The newest refresh token and when the current tokens expire. The
	// repository keeps every token the session issued, with when it was
	// replaced, so that reuse can be detected.
	token          [sha256.Size]byte
	tokenExpiresAt time.Time
	// rotatedAt is set by a Refresh that replaced every current token.
	rotatedAt *time.Time
	// client and lastUsedAt say where and when the session was last used.
	client     activity.Client
	lastUsedAt time.Time
	// confidential marks a session an app got with its secret key.
	confidential bool
	// organization is the one the session's access tokens speak for, or zero.
	organization uuid.UUID
	// device is what the client told of itself when it signed in.
	device Device
	// endReason says why the session ended, once it has.
	endReason EndReason
	// signOn marks the single sign-on of a browser at ward's login page, and
	// signOnID is the sign-on a session of an app was started from, or zero.
	signOn   bool
	signOnID uuid.UUID
	// authenticatedAt is when the user signed in, for a session started later
	// from a sign-on, or zero.
	authenticatedAt time.Time
	// clientID is the registered client the session was given to, for the
	// resource, or both zero for an app's own.
	clientID uuid.UUID
	resource string
}

// EndReason says why a session ended.
type EndReason string

const (
	// Logout is a sign-out with the session's refresh token.
	Logout EndReason = "logout"
	// Revoked is the user ending the session, or all of theirs, from a
	// signed-in client.
	Revoked EndReason = "revoked"
	// Replaced is a newer sign-in on the same device, or on the same
	// platform under a login policy that replaces sessions.
	Replaced EndReason = "replaced"
	// SessionLimit is a newer sign-in that took the user over the app's
	// limit of open sessions.
	SessionLimit EndReason = "session_limit"
	// PasswordChanged is the user changing their password elsewhere.
	PasswordChanged EndReason = "password_changed"
	// PasswordReset is a password reset with a mailed link.
	PasswordReset EndReason = "password_reset"
	// PasswordRemoved: a code proved the account's address or number for the
	// first time, which removes the password someone else may have set.
	PasswordRemoved EndReason = "password_removed"
	// TwoFactorEnabled is the user turning a second factor on elsewhere,
	// which the session was never asked for.
	TwoFactorEnabled EndReason = "two_factor_enabled"
	// UserDisabled is the operator disabling the user.
	UserDisabled EndReason = "user_disabled"
	// UserDeleted is the account being deleted.
	UserDeleted EndReason = "user_deleted"
	// TokenReused is a replaced refresh token coming back, which means it
	// leaked.
	TokenReused EndReason = "token_reused"
	// Expired is the session not being refreshed in time, or reaching its
	// lifetime.
	Expired EndReason = "expired"
)

// Start opens a session and returns it with its first refresh token.
func Start(id, appID, userID uuid.UUID, now time.Time, p Policy) (*Session, string) {
	s := &Session{id: id, appID: appID, userID: userID, createdAt: now, expiresAt: now.Add(p.Lifetime), lastUsedAt: now}
	return s, s.issue(now, p)
}

// Restore rebuilds a stored session. Only repositories call it.
func Restore(id, appID, userID uuid.UUID, createdAt, expiresAt time.Time, endedAt *time.Time, current [sha256.Size]byte, tokenExpiresAt time.Time) *Session {
	return &Session{
		id: id, appID: appID, userID: userID, createdAt: createdAt, expiresAt: expiresAt,
		endedAt: endedAt, token: current, tokenExpiresAt: tokenExpiresAt, lastUsedAt: createdAt,
	}
}

// Seen records a use of the session. What the client does not tell keeps
// its earlier value.
func (s *Session) Seen(c activity.Client, at time.Time) {
	if c.IP != "" {
		s.client.IP = c.IP
	}
	if c.UserAgent != "" {
		s.client.UserAgent = c.UserAgent
	}
	s.lastUsedAt = at
}

// ParseID parses a session ID. A malformed one names no session.
func ParseID(s string) (uuid.UUID, error) {
	id, err := uuid.Parse(s)
	if err != nil {
		return uuid.UUID{}, ErrNotFound
	}
	return id, nil
}

// shorten ends the session earlier if p says that it lasts too long.
func (s *Session) shorten(p Policy) {
	if end := s.createdAt.Add(p.Lifetime); p.Shortens && end.Before(s.expiresAt) {
		s.expiresAt = end
		if s.tokenExpiresAt.After(end) {
			s.tokenExpiresAt = end
		}
	}
}

func (s *Session) issue(now time.Time, p Policy) string {
	plain, digest := seal.GenerateOpaqueToken()
	s.token = digest
	s.tokenExpiresAt = now.Add(p.Idle)
	if s.tokenExpiresAt.After(s.expiresAt) {
		s.tokenExpiresAt = s.expiresAt
	}
	return plain
}

// Refresh exchanges a refresh token presented by an app for a new one.
//
// Presenting a current token replaces it: every current token of the
// session becomes replaced, and the new one is the only current token.
// Presenting a token replaced less than Policy.ReuseGrace ago issues a new
// current token too, but replaces nothing, so that whatever the client did
// with the token that replaced it still works. Any other replaced token
// means it leaked: the session ends, and Refresh reports ErrInvalidToken.
//
// The grace serves two clients that are not at fault: one whose response
// was lost after the rotation, and so retries with the token it has, and
// a browser whose tabs refresh at once with the one cookie they share, so
// that one of them presents the token another just replaced, while the
// cookie ends up holding either of the new tokens. Both are current until
// one of them is presented.
//
// The cost is in what a stolen token can do. Used within the grace, before
// or after its owner, it obtains a current token alongside the owner's,
// and nothing is revoked yet. Detection waits for the next rotation: the
// first of the two to refresh replaces the other's token, whose next use,
// once the grace has passed, ends the session for both. The thief thus
// keeps access until then, typically one access-token lifetime, where a
// zero grace would end the session at once. The window does not move:
// tokens issued in the grace leave the presented token's replacement time
// as it was, so the grace cannot be stretched by using it repeatedly.
func (s *Session) Refresh(appID uuid.UUID, presented Presented, now time.Time, p Policy) (string, error) {
	s.rotatedAt = nil
	switch {
	// A sign-on is ward's own, not an app's to refresh.
	case appID != s.appID || s.endedAt != nil || s.signOn:
		return "", ErrInvalidToken
	case presented.ReplacedAt != nil && !now.Before(presented.ReplacedAt.Add(p.ReuseGrace)):
		s.End(now, TokenReused)
		return "", ErrTokenReused
	}
	s.shorten(p)
	if !now.Before(s.tokenExpiresAt) {
		return "", ErrInvalidToken
	}
	if presented.ReplacedAt == nil {
		s.rotatedAt = &now
	}
	return s.issue(now, p), nil
}

// MakeConfidential records that the app got the session, new or restored,
// with its secret key, which refreshing it then takes too.
func (s *Session) MakeConfidential() { s.confidential = true }

// IsConfidential reports whether refreshing takes the app's secret key.
func (s *Session) IsConfidential() bool { return s.confidential }

// SwitchOrganization makes the session's access tokens speak for an
// organization of the user's, or for none with the zero ID.
func (s *Session) SwitchOrganization(id uuid.UUID) { s.organization = id }

// Organization is the one the session's access tokens speak for, or zero.
func (s *Session) Organization() uuid.UUID { return s.organization }

// MakeSignOn makes the session, new or restored, a browser's single sign-on
// at ward's login page: it has no access tokens, no app refreshes it, and no
// login policy counts it. Sessions of the pool's apps are started from it.
func (s *Session) MakeSignOn() { s.signOn = true }

// IsSignOn reports whether the session is a single sign-on.
func (s *Session) IsSignOn() bool { return s.signOn }

// StartFrom records the sign-on that the session, new or restored, was
// started from.
func (s *Session) StartFrom(signOnID uuid.UUID) { s.signOnID = signOnID }

// AuthenticatedOn records that the user signed in at t, before the session,
// new or restored, started: at the sign-on it was started from.
func (s *Session) AuthenticatedOn(t time.Time) { s.authenticatedAt = t }

// AuthenticatedAt is when the user signed in: when the session started,
// unless a sign-on of earlier gave it without asking them.
func (s *Session) AuthenticatedAt() time.Time {
	if s.authenticatedAt.IsZero() {
		return s.createdAt
	}
	return s.authenticatedAt
}

// GiveTo records that the session, new or restored, is a registered client's,
// which alone refreshes it, for the resource.
func (s *Session) GiveTo(clientID uuid.UUID, resource string) {
	s.clientID, s.resource = clientID, resource
}

// ClientID is the registered client whose the session is, or zero for an app's
// own.
func (s *Session) ClientID() uuid.UUID { return s.clientID }

// Resource is what a registered client asked the session for, or "".
func (s *Session) Resource() string { return s.resource }

// SignOnID is the sign-on the session was started from, or zero.
func (s *Session) SignOnID() uuid.UUID { return s.signOnID }

// Visit keeps an open sign-on alive as its browser comes back: it stays idle
// for Policy.Idle again, within its lifetime. Its token does not change, so
// that requests of one browser do not race for it. It fails with
// ErrInvalidToken for a session that is no sign-on or is not Open.
func (s *Session) Visit(now time.Time, p Policy) error {
	s.shorten(p)
	if !s.signOn || !s.Open(now) {
		return ErrInvalidToken
	}
	s.rotatedAt = nil
	s.tokenExpiresAt = now.Add(p.Idle)
	if s.tokenExpiresAt.After(s.expiresAt) {
		s.tokenExpiresAt = s.expiresAt
	}
	return nil
}

// Rotated reports when the last Refresh replaced the session's current
// tokens, which the repository then records as replaced then, and false
// when it replaced none.
func (s *Session) Rotated() (time.Time, bool) {
	if s.rotatedAt == nil {
		return time.Time{}, false
	}
	return *s.rotatedAt, true
}

// End signs the session out for the reason.
// Ending an ended session keeps the first time and reason.
func (s *Session) End(now time.Time, reason EndReason) {
	if s.endedAt == nil {
		s.endedAt, s.endReason = &now, reason
	}
}

// Open reports whether the session can still be used: it has not ended,
// and its newest refresh token has not expired.
func (s *Session) Open(now time.Time) bool {
	return s.endedAt == nil && now.Before(s.tokenExpiresAt) && now.Before(s.expiresAt)
}

func (s *Session) ID() uuid.UUID             { return s.id }
func (s *Session) AppID() uuid.UUID          { return s.appID }
func (s *Session) UserID() uuid.UUID         { return s.userID }
func (s *Session) CreatedAt() time.Time      { return s.createdAt }
func (s *Session) ExpiresAt() time.Time      { return s.expiresAt }
func (s *Session) EndedAt() *time.Time       { return s.endedAt }
func (s *Session) EndReason() EndReason      { return s.endReason }
func (s *Session) Token() [sha256.Size]byte  { return s.token }
func (s *Session) TokenExpiresAt() time.Time { return s.tokenExpiresAt }
func (s *Session) Client() activity.Client   { return s.client }
func (s *Session) LastUsedAt() time.Time     { return s.lastUsedAt }
