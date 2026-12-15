package sessions

import (
	"context"
	"errors"
	"uuid"

	"github.com/luminyra/ward/internal/domain/activity"
	"github.com/luminyra/ward/internal/domain/session"
	"github.com/luminyra/ward/internal/domain/user"
)

// AccessTokenVerifier reads the access tokens that an AccessTokenIssuer
// signed.
type AccessTokenVerifier interface {
	// Verify returns whom the token speaks for, or
	// session.ErrInvalidAccessToken for one that is not ward's or has
	// expired.
	Verify(ctx context.Context, token string) (session.Identity, error)
}

// Authenticate identifies the user of an access token on ward's own API.
// Beyond the token itself, it requires the token's session to be open and
// the account enabled, so that signing out, a password reset or disabling
// the account takes effect at once. It fails with
// session.ErrInvalidAccessToken. Before accessing storage, check receives the
// verified user ID, or a zero ID for an invalid credential.
func (s *Service) Authenticate(ctx context.Context, accessToken string, check func(uuid.UUID) error) (session.Identity, error) {
	who, err := s.Verifier.Verify(ctx, accessToken)
	if check != nil && (err == nil || errors.Is(err, session.ErrInvalidAccessToken)) {
		id := who.UserID
		if err != nil {
			id = uuid.UUID{}
		}
		if denied := check(id); denied != nil {
			return session.Identity{}, denied
		}
	}
	if err != nil {
		return session.Identity{}, err
	}
	found, err := s.Sessions.Get(ctx, who.SessionID)
	if errors.Is(err, session.ErrNotFound) {
		return session.Identity{}, session.ErrInvalidAccessToken
	}
	if err != nil {
		return session.Identity{}, err
	}
	if found.UserID() != who.UserID || found.AppID() != who.AppID || !found.Open(s.Clock.Now()) {
		return session.Identity{}, session.ErrInvalidAccessToken
	}
	u, err := s.Users.Get(ctx, who.UserID)
	if errors.Is(err, user.ErrNotFound) || (err == nil && !u.CanSignIn()) {
		return session.Identity{}, session.ErrInvalidAccessToken
	}
	if err != nil {
		return session.Identity{}, err
	}
	return who, nil
}

// OpenSessions lists the user's open sessions, oldest first.
func (s *Service) OpenSessions(ctx context.Context, who session.Identity) ([]*session.Session, error) {
	return s.Sessions.OpenOfUser(ctx, who.UserID, s.Clock.Now())
}

// Revoke signs one of the user's sessions out, or fails with
// session.ErrNotFound.
func (s *Service) Revoke(ctx context.Context, who session.Identity, id uuid.UUID) error {
	return s.Tx.Tx(ctx, func(ctx context.Context) error {
		// A code being traded starts its session under this lock, which a
		// sign-on being revoked must not miss.
		if err := s.lockUser(ctx, who.UserID); err != nil {
			return err
		}
		now := s.Clock.Now()
		ended, err := s.Sessions.End(ctx, who.UserID, id, now, session.Revoked)
		if err != nil {
			return err
		}
		// Signing a browser out of ward signs it out of what it signed in to.
		if ended.IsSignOn() {
			if _, err := s.Sessions.EndSignOn(ctx, who.UserID, id, now, session.Revoked); err != nil {
				return err
			}
		}
		return s.record(ctx, who.UserID, activity.SessionRevoked)
	})
}

// RevokeAll signs every device of the user out.
func (s *Service) RevokeAll(ctx context.Context, who session.Identity) error {
	return s.Tx.Tx(ctx, func(ctx context.Context) error {
		if err := s.lockUser(ctx, who.UserID); err != nil {
			return err
		}
		// Sign-ins waiting for a second factor are on their way in too.
		if err := s.Pending.DeleteAllOfUser(ctx, who.UserID); err != nil {
			return err
		}
		if _, err := s.Sessions.EndAllOfUser(ctx, who.UserID, uuid.UUID{}, s.Clock.Now(), session.Revoked); err != nil {
			return err
		}
		return s.record(ctx, who.UserID, activity.SessionsRevoked)
	})
}
