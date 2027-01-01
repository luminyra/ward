package accounts

import (
	"context"
	"errors"
	"uuid"

	"github.com/luminyra/veto"
	"github.com/luminyra/ward/internal/application/admission"
	"github.com/luminyra/ward/internal/domain/activity"
	"github.com/luminyra/ward/internal/domain/app"
	"github.com/luminyra/ward/internal/domain/user"
)

// Registration signs up an end user in an app, with an email address or a
// username.
type Registration struct {
	InviteCode  string
	AppID       uuid.UUID
	Email       string
	Username    string
	Password    string
	DisplayName string
}

// Register signs a user up to the app's pool with a password; it fails with
// app.ErrMethodDisabled when the app does not sign in by one. It reports every invalid field
// at once, then hashes the password and stores the user, mailing a
// verification link to an address.
//
// A duplicate address succeeds the same way after the same hashing work, and
// its owner gets a notice instead, so that neither the response nor its
// timing reveals which addresses are registered. A username is chosen to be
// seen, and a taken one fails with user.ErrUsernameTaken, and a reserved one
// with user.ErrUsernameReserved. An account of an address gets a username too
// if the policy of the pool gives them.
func (s *Service) Register(ctx context.Context, r Registration) error {
	a, err := s.Apps.Get(ctx, r.AppID)
	if err != nil {
		return err
	}
	if !a.SignsIn(app.Password) {
		return app.ErrMethodDisabled
	}
	id, idErr := signUpIdentifier(a, r.Email, r.Username)
	password, passwordErr := s.newPassword(ctx, a, "password", r.Password, id)
	if err := veto.All(idErr, passwordErr); err != nil {
		return err
	}
	if id.Kind() == user.UsernameKind && a.UsernamePolicy().Reserves(id) {
		return user.ErrUsernameReserved
	}
	if err := s.Throttle.Allow(ctx, a, id); err != nil {
		return err
	}
	hash, err := s.Hasher.Hash(ctx, password.Plain())
	if err != nil {
		return err
	}
	userID := uuid.NewV7()
	err = admission.Create(ctx, s.Tx, s.Invitations, admission.SignUp{App: a, Code: r.InviteCode, UserID: userID, Holder: admission.Holder(id)}, func(ctx context.Context) error {
		u, err := user.Register(userID, a.PoolID(), id, r.DisplayName, hash, s.Clock.Now())
		if err != nil {
			return err
		}
		if err := user.GiveUsername(ctx, s.Users, u, a.UsernamePolicy()); err != nil {
			return err
		}
		if err := s.Users.Add(ctx, u); err != nil {
			return err
		}
		if err := s.record(ctx, u.ID(), activity.Registered); err != nil {
			return err
		}
		return s.sendToken(ctx, a, u, user.VerifyEmail)
	})
	if errors.Is(err, user.ErrEmailTaken) {
		err = s.notify(ctx, a, AccountExistsMail, emailOf(id))
	}
	return err
}

// signUpIdentifier reads the one identifier of a registration, of a kind that
// the app signs accounts up with.
func signUpIdentifier(a *app.App, email, username string) (user.Identifier, error) {
	if email != "" && username != "" {
		return user.Identifier{}, veto.Field("username", username, veto.NewRule("ONE_IDENTIFIER",
			"cannot come with an email address; an account signs up with one of them", func(string) bool { return false }))
	}
	var (
		id  user.Identifier
		err error
	)
	// With neither given, the missing one is the one the app asks for.
	if username != "" || email == "" && !a.SignsUp(user.EmailKind) && a.SignsUp(user.UsernameKind) {
		id, err = user.ParseUsername(username)
	} else {
		var address user.Email
		address, err = user.ParseEmail(email)
		id = address.Identifier()
	}
	if err != nil {
		return user.Identifier{}, err
	}
	return id, veto.Field(string(id.Kind()), id.Kind(), veto.NewRule("SIGN_UP_CLOSED",
		"is not what this app signs accounts up with", a.SignsUp))
}
