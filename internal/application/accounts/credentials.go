package accounts

import (
	"context"
	"errors"
	"time"
	"uuid"

	"github.com/luminyra/veto"
	"github.com/luminyra/ward/internal/domain/activity"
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
	password, passwordErr := s.newPassword(ctx, "new_password", c.New, u.Email())
	if err := veto.All(veto.Field("current_password", c.Current, veto.Required), passwordErr); err != nil {
		return err
	}
	if err := s.checkPassword(ctx, u, c.Current); err != nil {
		return err
	}
	hash, err := s.Hasher.Hash(ctx, password.Plain())
	if err != nil {
		return err
	}
	a, err := s.Apps.Get(ctx, who.AppID)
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
		return s.Mailer.Send(ctx, notice(a, PasswordChangedMail, current.Email()))
	})
}

// checkPassword fails with user.ErrWrongPassword unless password is u's.
// It counts as a guess at the account.
func (s *Service) checkPassword(ctx context.Context, u *user.User, password string) error {
	if err := s.Guesses.Allow(ctx, u.AppID(), u.Email()); err != nil {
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
	return s.Tx.Tx(ctx, func(ctx context.Context) error {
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
	return revoke(ctx, s.Sessions, s.Tokens, userID, keep, s.Clock.Now(), reason)
}

// revoke ends the user's sessions but keep for the reason and voids their
// mailed links, which were meant for the credentials the user had.
func revoke(ctx context.Context, sessions Sessions, tokens user.LinkTokenRepository, userID, keep uuid.UUID, now time.Time, reason session.EndReason) error {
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
	if err := veto.Field("password", password, veto.Required); err != nil {
		return err
	}
	if err := s.checkPassword(ctx, u, password); err != nil {
		return err
	}
	a, err := s.Apps.Get(ctx, who.AppID)
	if err != nil {
		return err
	}
	return s.confirmed(ctx, who, u, func(ctx context.Context, current *user.User) error {
		// The sessions go with the user; ending them first tells of it.
		if _, err := s.Sessions.EndAllOfUser(ctx, current.ID(), uuid.UUID{}, s.Clock.Now(), session.UserDeleted); err != nil {
			return err
		}
		if err := s.Users.Delete(ctx, current.ID()); err != nil {
			return err
		}
		return s.Mailer.Send(ctx, notice(a, AccountDeletedMail, current.Email()))
	})
}
