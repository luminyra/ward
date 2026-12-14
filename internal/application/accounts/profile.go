package accounts

import (
	"context"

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
