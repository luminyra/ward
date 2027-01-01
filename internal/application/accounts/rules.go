package accounts

import (
	"context"
	"uuid"

	"github.com/luminyra/ward/internal/domain/app"
	"github.com/luminyra/ward/internal/domain/user"
)

// Rules are what a page needs to know before it asks someone to sign up or to
// choose a password. Anyone may read them, so they hold nothing that helps to
// attack an account, such as its limits.
type Rules struct {
	Passwords user.PasswordPolicy
	SignIn    []app.Method
	SignUp    []user.Kind
	Admission string
}

// Rules returns those of the app, or app.ErrNotFound.
func (s *Service) Rules(ctx context.Context, appID uuid.UUID) (Rules, error) {
	a, err := s.Apps.Get(ctx, appID)
	if err != nil {
		return Rules{}, err
	}
	return Rules{Passwords: a.PasswordPolicy(), SignIn: a.SignIn(), SignUp: a.SignUp(), Admission: a.Admission()}, nil
}
