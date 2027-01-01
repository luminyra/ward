package accounts

import (
	"context"
	"errors"
	"time"
	"uuid"

	"github.com/luminyra/veto"
	"github.com/luminyra/ward/internal/domain/activity"
	"github.com/luminyra/ward/internal/domain/app"
	"github.com/luminyra/ward/internal/domain/session"
	"github.com/luminyra/ward/internal/domain/user"
)

// PasswordChange replaces the password of a signed-in user.
type PasswordChange struct {
	Current string
	New     string
}

// ChangePassword applies a PasswordChange. It fails with
// user.ErrWrongPassword when Current is not the password. Success ends the
// user's other sessions, voids their mailed links and mails a notice.
func (s *Service) ChangePassword(ctx context.Context, who session.Identity, c PasswordChange) error {
	u, err := s.Users.Get(ctx, who.UserID)
	if err != nil {
		return err
	}
	a, err := s.Apps.Get(ctx, who.AppID)
	if err != nil {
		return err
	}
	password, passwordErr := s.newPassword(ctx, a, "new_password", c.New, identifiers(u)...)
	if err := veto.All(passwordGiven(u, "current_password", c.Current), passwordErr); err != nil {
		return err
	}
	if err := s.confirm(ctx, who, u, c.Current); err != nil {
		return err
	}
	hash, err := s.Hasher.Hash(ctx, password.Plain())
	if err != nil {
		return err
	}
	return s.confirmed(ctx, who, u, func(ctx context.Context, current *user.User) error {
		err := s.Users.Update(ctx, current.ID(), func(u *user.User) error { return u.ChangePassword(hash) })
		if err != nil {
			return err
		}
		if err := s.revoke(ctx, current.ID(), who.SessionID, session.PasswordChanged); err != nil {
			return err
		}
		if err := s.record(ctx, current.ID(), activity.PasswordChanged); err != nil {
			return err
		}
		return s.notify(ctx, a, PasswordChangedMail, current.Email())
	})
}

// RecentSignIn is how lately a user without a password must have signed in to
// do what otherwise takes the password, and any user to connect a provider on
// ward's pages.
const RecentSignIn = 10 * time.Minute

// passwordGiven reports the field a user with a password left empty.
func passwordGiven(u *user.User, field, password string) error {
	if !u.HasPassword() {
		return nil
	}
	return veto.Field(field, password, veto.Required)
}

// confirm checks that it is the account's owner who asks: by the password,
// or, for a user without one, by their having signed in lately, failing with
// session.ErrReauthenticate otherwise.
func (s *Service) confirm(ctx context.Context, who session.Identity, u *user.User, password string) error {
	if u.HasPassword() {
		a, err := s.Apps.Get(ctx, who.AppID)
		if err != nil {
			return err
		}
		return s.checkPassword(ctx, a, u, password)
	}
	signedIn, err := s.Sessions.Get(ctx, who.SessionID)
	if errors.Is(err, session.ErrNotFound) {
		return session.ErrInvalidAccessToken
	}
	if err != nil {
		return err
	}
	if s.Clock.Now().Sub(signedIn.AuthenticatedAt()) > RecentSignIn {
		return session.ErrReauthenticate
	}
	return nil
}

// checkPassword fails with user.ErrWrongPassword unless password is u's.
// It counts as a guess at the account, which is of the app's pool.
func (s *Service) checkPassword(ctx context.Context, a *app.App, u *user.User, password string) error {
	if err := s.Guesses.Allow(ctx, a, u.Handle()); err != nil {
		return err
	}
	matched, _, err := s.Hasher.Verify(ctx, password, u.PasswordHash())
	if err != nil {
		return err
	}
	if !matched {
		if err := s.record(ctx, u.ID(), activity.PasswordRejected); err != nil {
			return err
		}
		return user.ErrWrongPassword
	}
	return nil
}

// confirmed runs fn in a transaction that holds the user's lock, provided
// that what allowed the request still holds: the password that checkPassword
// matched against u is the user's, the account is enabled and the caller's
// session is open. Any of them may have changed while the password was
// checked.
func (s *Service) confirmed(ctx context.Context, who session.Identity, u *user.User, fn func(context.Context, *user.User) error) error {
	return s.confirmedAfter(ctx, who, u, func(context.Context) error { return nil }, fn)
}

// confirmedAfter is confirmed with first run in the transaction before the
// user is locked.
func (s *Service) confirmedAfter(ctx context.Context, who session.Identity, u *user.User, first func(context.Context) error, fn func(context.Context, *user.User) error) error {
	return s.Tx.Tx(ctx, func(ctx context.Context) error {
		if err := first(ctx); err != nil {
			return err
		}
		current, err := s.Users.Lock(ctx, u.ID())
		if err != nil {
			return err
		}
		if current.PasswordHash() != u.PasswordHash() {
			return user.ErrWrongPassword
		}
		signedIn, err := s.Sessions.Get(ctx, who.SessionID)
		if errors.Is(err, session.ErrNotFound) {
			return session.ErrInvalidAccessToken
		}
		if err != nil {
			return err
		}
		if !current.CanSignIn() || !signedIn.Open(s.Clock.Now()) {
			return session.ErrInvalidAccessToken
		}
		return fn(ctx, current)
	})
}

func (s *Service) revoke(ctx context.Context, userID, keep uuid.UUID, reason session.EndReason) error {
	return revoke(ctx, s.Sessions, s.Tokens, s.Pending, userID, keep, s.Clock.Now(), reason)
}

// revoke ends the user's sessions but keep for the reason, forgets the
// sign-ins that wait for a second factor and voids their mailed links, all of
// which were meant for the credentials the user had.
func revoke(ctx context.Context, sessions Sessions, tokens user.LinkTokenRepository, pending PendingSignIns,
	userID, keep uuid.UUID, now time.Time, reason session.EndReason) error {
	if err := pending.DeleteAllOfUser(ctx, userID); err != nil {
		return err
	}
	if _, err := sessions.EndAllOfUser(ctx, userID, keep, now, reason); err != nil {
		return err
	}
	return tokens.DeleteAllOfUser(ctx, userID)
}

// Delete removes the account, once the user has confirmed with their
// password, and mails a notice.
func (s *Service) Delete(ctx context.Context, who session.Identity, password string) error {
	u, err := s.Users.Get(ctx, who.UserID)
	if err != nil {
		return err
	}
	if err := passwordGiven(u, "password", password); err != nil {
		return err
	}
	if err := s.confirm(ctx, who, u, password); err != nil {
		return err
	}
	a, err := s.Apps.Get(ctx, who.AppID)
	if err != nil {
		return err
	}
	return s.confirmedAfter(ctx, who, u, func(ctx context.Context) error { return keepAdmin(ctx, s.Admins, u.ID()) }, func(ctx context.Context, current *user.User) error {
		// The sessions go with the user; ending them first tells of it.
		if _, err := s.Sessions.EndAllOfDeleted(ctx, current.ID(), s.Clock.Now()); err != nil {
			return err
		}
		if err := s.Users.Delete(ctx, current.ID()); err != nil {
			return err
		}
		return s.notify(ctx, a, AccountDeletedMail, current.Email())
	})
}
