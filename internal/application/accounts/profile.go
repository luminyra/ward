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

// ProfileChange is what a user goes by: the fields that are not nil change,
// and empty ones are cleared.
type ProfileChange struct {
	DisplayName *string
	Picture     *string
}

// apply changes u, or reports every invalid field as a validation error.
func (c ProfileChange) apply(u *user.User) error {
	var nameErr, pictureErr error
	if c.DisplayName != nil {
		nameErr = u.Rename(*c.DisplayName)
	}
	if c.Picture != nil {
		var picture user.Picture
		if picture, pictureErr = user.ParsePicture(*c.Picture); pictureErr == nil {
			u.SetPicture(picture)
		}
	}
	return veto.All(nameErr, pictureErr)
}

// UpdateProfile changes what the user goes by.
func (s *Service) UpdateProfile(ctx context.Context, who session.Identity, change ProfileChange) (*user.User, error) {
	var updated *user.User
	err := s.Users.Update(ctx, who.UserID, func(u *user.User) error {
		updated = u
		return change.apply(u)
	})
	if err != nil {
		return nil, err
	}
	return updated, nil
}

// SetUsername sets what the user signs in with besides any address, once they
// confirm it with their password, or, having none, by a recent sign-in. It
// fails with user.ErrWrongPassword, with session.ErrReauthenticate, with
// user.ErrUsernameTaken, as user.User.SetUsername does within the policy of the
// user's pool, and reports a malformed username as a validation error.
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
	policy, err := s.UsernamePolicy(ctx, who)
	if err != nil {
		return nil, err
	}
	// Tried on a copy first, so that no password is asked for a change that the
	// policy refuses.
	attempt := *u
	if err := attempt.SetUsername(id, policy, s.Clock.Now()); err != nil {
		return nil, err
	}
	if err := s.confirm(ctx, who, u, password); err != nil {
		return nil, err
	}
	var named *user.User
	err = s.confirmed(ctx, who, u, func(ctx context.Context, current *user.User) error {
		err := s.Users.Update(ctx, current.ID(), func(u *user.User) error {
			named = u
			return u.SetUsername(id, policy, s.Clock.Now())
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

// UsernamePolicy is how the signed-in user may choose their username.
func (s *Service) UsernamePolicy(ctx context.Context, who session.Identity) (user.UsernamePolicy, error) {
	a, err := s.Apps.Get(ctx, who.AppID)
	if err != nil {
		return user.UsernamePolicy{}, err
	}
	return a.UsernamePolicy(), nil
}

// History returns a page of what happened to the account, newest first, and
// the before of the next page.
func (s *Service) History(ctx context.Context, who session.Identity, before uuid.UUID, size int) ([]*activity.Event, uuid.UUID, error) {
	return activity.List(ctx, s.Events, who.UserID, before, size)
}
