package sessions

import (
	"context"
	"errors"
	"uuid"

	"github.com/luminyra/seal"
	"github.com/luminyra/ward/internal/domain/activity"
	"github.com/luminyra/ward/internal/domain/app"
	"github.com/luminyra/ward/internal/domain/session"
	"github.com/luminyra/ward/internal/domain/user"
)

type signOnKey struct{}

// ForSignOn marks ctx as that of ward's login page: a sign-in with it,
// whichever way, starts the browser's single sign-on rather than a session of
// the app. Its Tokens hold only the refresh token, which the page keeps in a
// cookie.
func ForSignOn(ctx context.Context) context.Context {
	return context.WithValue(ctx, signOnKey{}, true)
}

func isForSignOn(ctx context.Context) bool {
	on, _ := ctx.Value(signOnKey{}).(bool)
	return on
}

// SignOn returns the sign-on that token names and keeps it alive. It fails
// with session.ErrInvalidToken unless it is open and its user, who may sign
// in, is of the app's pool.
func (s *Service) SignOn(ctx context.Context, a *app.App, token string) (*session.Session, error) {
	if token == "" {
		return nil, session.ErrInvalidToken
	}
	now := s.Clock.Now()
	var found *session.Session
	err := s.Sessions.UpdateByToken(ctx, seal.HashOpaqueToken(token), func(ctx context.Context, signOn *session.Session, _ session.Presented) error {
		u, err := s.Users.Get(ctx, signOn.UserID())
		switch {
		case errors.Is(err, user.ErrNotFound):
			return session.ErrInvalidToken
		case err != nil:
			return err
		case !u.CanSignIn() || u.PoolID() != a.PoolID():
			return session.ErrInvalidToken
		}
		// It lasts as the sessions do of the app that it was signed in through.
		at := a
		if signOn.AppID() != a.ID() {
			if at, err = s.Apps.Get(ctx, signOn.AppID()); err != nil {
				return err
			}
		}
		if err := signOn.Visit(now, s.policyOf(at)); err != nil {
			return err
		}
		signOn.Seen(activity.ClientFrom(ctx), now)
		found = signOn
		return nil
	})
	if err != nil {
		return nil, err
	}
	return found, nil
}

// FindSignOn returns the sign-on that token names, open or not, of a user of
// the app's pool, or session.ErrInvalidToken. Sessions started from a sign-on
// may outlast it.
func (s *Service) FindSignOn(ctx context.Context, a *app.App, token string) (*session.Session, error) {
	if token == "" {
		return nil, session.ErrInvalidToken
	}
	var found *session.Session
	err := s.Sessions.UpdateByToken(ctx, seal.HashOpaqueToken(token), func(ctx context.Context, signOn *session.Session, _ session.Presented) error {
		u, err := s.Users.Get(ctx, signOn.UserID())
		switch {
		case errors.Is(err, user.ErrNotFound):
			return session.ErrInvalidToken
		case err != nil:
			return err
		case !signOn.IsSignOn() || u.PoolID() != a.PoolID():
			return session.ErrInvalidToken
		}
		found = signOn
		return nil
	})
	if err != nil {
		return nil, err
	}
	return found, nil
}

// ReplaceSignOn makes the sign-on of token the browser's in place of the one
// of previous, which may be "", and returns it. What was started from the
// earlier one of the same user is then signed out with the new one; another
// user's is signed out now, since this browser can no longer do it.
func (s *Service) ReplaceSignOn(ctx context.Context, a *app.App, previous, token string) (*session.Session, error) {
	signOn, err := s.FindSignOn(ctx, a, token)
	if err != nil {
		return nil, err
	}
	earlier, err := s.FindSignOn(ctx, a, previous)
	switch {
	case errors.Is(err, session.ErrInvalidToken):
		return signOn, nil
	case err != nil:
		return nil, err
	case earlier.ID() == signOn.ID():
		return signOn, nil
	case earlier.UserID() != signOn.UserID():
		return signOn, s.endSignOn(ctx, earlier.UserID(), earlier.ID())
	}
	err = s.Tx.Tx(ctx, func(ctx context.Context) error {
		if err := s.lockUser(ctx, signOn.UserID()); err != nil {
			return err
		}
		if err := s.Sessions.MoveSignOn(ctx, signOn.UserID(), earlier.ID(), signOn.ID()); err != nil {
			return err
		}
		_, err := s.Sessions.End(ctx, signOn.UserID(), earlier.ID(), s.Clock.Now(), session.Replaced)
		if errors.Is(err, session.ErrNotFound) {
			return nil
		}
		return err
	})
	return signOn, err
}

// SignOut ends the sign-on that token names, with every session started from
// it, telling their apps. A token that names none is signed out already.
func (s *Service) SignOut(ctx context.Context, a *app.App, token string) error {
	signOn, err := s.FindSignOn(ctx, a, token)
	if errors.Is(err, session.ErrInvalidToken) {
		return nil
	}
	if err != nil {
		return err
	}
	return s.endSignOn(ctx, signOn.UserID(), signOn.ID())
}

// SignOutOf does as SignOut for the sign-on that the user's session, as an ID
// token names it, was started from.
func (s *Service) SignOutOf(ctx context.Context, userID, sessionID uuid.UUID) error {
	found, err := s.Sessions.Get(ctx, sessionID)
	if errors.Is(err, session.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	if found.UserID() != userID || found.SignOnID() == (uuid.UUID{}) {
		return nil
	}
	return s.endSignOn(ctx, userID, found.SignOnID())
}

// endSignOn ends what is open of the sign-on and the sessions started from it.
// It records a sign-out if there was anything to end.
func (s *Service) endSignOn(ctx context.Context, userID, signOnID uuid.UUID) error {
	return s.Tx.Tx(ctx, func(ctx context.Context) error {
		// A code being traded starts its session under this lock.
		if err := s.lockUser(ctx, userID); err != nil {
			return err
		}
		ended, err := s.Sessions.EndSignOn(ctx, userID, signOnID, s.Clock.Now(), session.Logout)
		if err != nil || len(ended) == 0 {
			return err
		}
		return s.record(ctx, userID, activity.SignedOut)
	})
}

// UserOf returns the account of an access token; see Authenticate.
func (s *Service) UserOf(ctx context.Context, accessToken string, check func(uuid.UUID) error) (*user.User, uuid.UUID, error) {
	who, err := s.Authenticate(ctx, accessToken, check)
	if err != nil {
		return nil, uuid.UUID{}, err
	}
	u, err := s.Users.Get(ctx, who.UserID)
	return u, who.AppID, err
}

// lockUser holds the user for the rest of the transaction, as open does while
// it starts a session, so that what is being ended is not being started. A
// user who is gone has none starting.
func (s *Service) lockUser(ctx context.Context, userID uuid.UUID) error {
	_, err := s.Users.Lock(ctx, userID)
	if errors.Is(err, user.ErrNotFound) {
		return nil
	}
	return err
}
