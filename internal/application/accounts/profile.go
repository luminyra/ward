package accounts

import (
	"context"
	"uuid"

	"github.com/luminyra/veto"
	"github.com/luminyra/ward/internal/domain/activity"
	"github.com/luminyra/ward/internal/domain/session"
	"github.com/luminyra/ward/internal/domain/user"
)

// Profile returns the signed-in user.
func (s *Service) Profile(ctx context.Context, who session.Identity) (*user.User, error) {
	return s.Users.Get(ctx, who.UserID)
}

// Rename sets the name the user goes by, which may be empty.
func (s *Service) Rename(ctx context.Context, who session.Identity, displayName string) (*user.User, error) {
	var renamed *user.User
	err := s.Users.Update(ctx, who.UserID, func(u *user.User) error {
		renamed = u
		return u.Rename(displayName)
	})
	if err != nil {
		return nil, err
	}
	return renamed, nil
}

// SetUsername sets what the user signs in with besides any address, once they
// confirm it with their password, or, having none, by a recent sign-in. It
// fails with user.ErrWrongPassword, with session.ErrReauthenticate, with
// user.ErrUsernameTaken, and reports a malformed username as a validation
// error.
func (s *Service) SetUsername(ctx context.Context, who session.Identity, username, password string) (*user.User, error) {
	u, err := s.Users.Get(ctx, who.UserID)
	if err != nil {
		return nil, err
	}
	id, idErr := user.ParseUsername(username)
	if err := veto.All(
		idErr,
		veto.Field("username", id.String(), user.NotPassword(password)),
		passwordGiven(u, "password", password),
	); err != nil {
		return nil, err
	}
	if err := s.confirm(ctx, who, u, password); err != nil {
		return nil, err
	}
	var named *user.User
	err = s.confirmed(ctx, who, u, func(ctx context.Context, current *user.User) error {
		err := s.Users.Update(ctx, current.ID(), func(u *user.User) error {
			named = u
			return u.SetUsername(id)
		})
		if err != nil {
			return err
		}
		return s.record(ctx, current.ID(), activity.UsernameChanged)
	})
	if err != nil {
		return nil, err
	}
	return named, nil
}

// History returns a page of what happened to the account, newest first, and
// the before of the next page.
func (s *Service) History(ctx context.Context, who session.Identity, before uuid.UUID, size int) ([]*activity.Event, uuid.UUID, error) {
	return activity.List(ctx, s.Events, who.UserID, before, size)
}
