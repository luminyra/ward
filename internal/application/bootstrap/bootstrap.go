// Package bootstrap gives ward its first administrator, who signs in to the
// web console at ward itself, and gives one who is locked out their way back.
package bootstrap

import (
	"context"
	"crypto/rand"
	"errors"
	"slices"
	"uuid"

	"github.com/luminyra/ward/internal/application/access"
	"github.com/luminyra/ward/internal/application/accounts"
	"github.com/luminyra/ward/internal/application/apps"
	"github.com/luminyra/ward/internal/application/usecase"
	"github.com/luminyra/ward/internal/domain/user"
)

// ErrDisabled reports an administrator whose account is disabled, which only
// Recover enables.
var ErrDisabled = errors.New("bootstrap: the account is disabled")

// Service bootstraps ward. All fields are required.
type Service struct {
	Apps     *apps.Manager
	Accounts *accounts.Operator
	Access   *access.Service
	Tx       usecase.Transactor
	// Role makes a user of the console's app an administrator.
	Role string
}

// Request says what there is to be.
type Request struct {
	// ConsoleURL is where the web console is served.
	ConsoleURL string
	// Username is the administrator's, whose account is created if there is
	// none.
	Username string
	// Recover gives an account that exists a new temporary password, enables
	// it, and removes its second factor, passkeys and connected providers.
	// Without it, the account's credentials stay as they are.
	Recover bool
}

// Result says what there is.
type Result struct {
	// ClientID is the ID of the console's app.
	ClientID uuid.UUID
	Username string
	// Password is a temporary password, or empty for an account that keeps
	// its own. Nothing keeps it but the caller.
	Password string
}

// Run makes the console's app work at the URL, and the user its
// administrator. Running it again changes nothing, but for Recover.
func (s *Service) Run(ctx context.Context, r Request) (Result, error) {
	username, err := user.ParseUsername(r.Username)
	if err != nil {
		return Result{}, err
	}
	console, err := s.Apps.EnsureConsole(ctx, r.ConsoleURL)
	if err != nil {
		return Result{}, err
	}
	result := Result{ClientID: console.ID(), Username: username.String()}
	// Whole or not at all, or an account could be left with a password that
	// nobody was told.
	err = s.Tx.Tx(ctx, func(ctx context.Context) error {
		result.Password = ""
		u, err := s.find(ctx, console.ID(), username)
		if err != nil {
			return err
		}
		switch {
		case u == nil:
			result.Password = rand.Text()
			u, err = s.Accounts.Create(ctx, accounts.NewUser{
				AppID: console.ID(), Username: username.String(), Password: result.Password, Temporary: true,
			})
		case r.Recover:
			result.Password = rand.Text()
			err = s.recover(ctx, console.ID(), u, result.Password)
		case !u.CanSignIn():
			err = ErrDisabled
		}
		if err != nil {
			return err
		}
		return s.promote(ctx, console.ID(), u.ID())
	})
	if err != nil {
		return Result{}, err
	}
	return result, nil
}

// find returns the user with the name, or nil.
func (s *Service) find(ctx context.Context, appID uuid.UUID, username user.Identifier) (*user.User, error) {
	found, _, err := s.Accounts.List(ctx, accounts.UserQuery{AppID: appID, Identifier: username.String()})
	if err != nil || len(found) == 0 {
		return nil, err
	}
	return found[0], nil
}

func (s *Service) recover(ctx context.Context, appID uuid.UUID, u *user.User, password string) error {
	if !u.CanSignIn() {
		if _, err := s.Accounts.Enable(ctx, appID, u.ID()); err != nil {
			return err
		}
	}
	if _, err := s.Accounts.ResetFactors(ctx, appID, u.ID()); err != nil {
		return err
	}
	_, err := s.Accounts.SetTemporaryPassword(ctx, appID, u.ID(), password)
	return err
}

// promote adds Role to those the user has in the app.
func (s *Service) promote(ctx context.Context, appID, userID uuid.UUID) error {
	has, err := s.Access.Of(ctx, appID, userID)
	if err != nil || slices.Contains(has.Roles, s.Role) {
		return err
	}
	_, err = s.Access.SetRoles(ctx, appID, userID, append(has.Roles, s.Role))
	return err
}
