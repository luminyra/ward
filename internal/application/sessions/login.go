package sessions

import (
	"context"
	"errors"
	"time"
	"uuid"

	"github.com/luminyra/veto"
	"github.com/luminyra/ward/internal/domain/activity"
	"github.com/luminyra/ward/internal/domain/session"
	"github.com/luminyra/ward/internal/domain/user"
	"github.com/luminyra/ward/pkg/timing"
)

// errPasswordChanged means that the stored hash changed while the password
// was checked against it.
var errPasswordChanged = errors.New("password changed during sign-in")

// Credentials sign a user in to an app, from the device, which may be the
// zero Device.
type Credentials struct {
	AppID    uuid.UUID
	Email    string
	Password string
	Device   session.Device
}

// failureFloor is the least time a failed sign-in takes. A wrong password
// is recorded against its account and an unknown address is not; the floor
// hides which happened.
const failureFloor = 250 * time.Millisecond

// Login starts a session on the device, ending such open sessions of the
// user as the app's login policy says; see session.LoginPolicy.Admit. It
// fails with session.ErrInvalidCredentials for an unknown address, a wrong
// password and a disabled account alike, after the same time, and with
// session.ErrSignInRejected, once the password matched, when the policy
// refuses the sign-in. A malformed address or device is a validation error,
// which reveals nothing about accounts.
func (s *Service) Login(ctx context.Context, c Credentials) (Tokens, error) {
	email, emailErr := user.ParseEmail(c.Email)
	if err := veto.All(
		emailErr,
		veto.Field("password", c.Password, veto.Required),
		veto.Field("device", c.Device, session.Device.Validate),
	); err != nil {
		return Tokens{}, err
	}
	if err := s.Throttle.Allow(ctx, c.AppID, email); err != nil {
		return Tokens{}, err
	}
	wait := timing.Floor(failureFloor)
	t, err := s.signInRetrying(ctx, c, email)
	if errors.Is(err, session.ErrInvalidCredentials) {
		if cut := wait(ctx); cut != nil {
			return Tokens{}, cut
		}
	}
	return t, err
}

// signInRetrying is signIn, once more if the password changed meanwhile.
func (s *Service) signInRetrying(ctx context.Context, c Credentials, email user.Email) (Tokens, error) {
	// A hash that changes under the check is either another sign-in
	// upgrading it, after which the password still matches, or a new
	// password, after which it does not: checking once more tells.
	for range 2 {
		t, err := s.signIn(ctx, c, email)
		if !errors.Is(err, errPasswordChanged) {
			return t, err
		}
	}
	return Tokens{}, session.ErrInvalidCredentials
}

// signIn checks the password and, if it is still the user's when the
// session is stored, returns the session's tokens.
func (s *Service) signIn(ctx context.Context, c Credentials, email user.Email) (Tokens, error) {
	u, err := s.Users.FindByEmail(ctx, c.AppID, email)
	if errors.Is(err, user.ErrNotFound) {
		if err := s.verifyDecoy(ctx, c.Password); err != nil {
			return Tokens{}, err
		}
		return Tokens{}, session.ErrInvalidCredentials
	}
	if err != nil {
		return Tokens{}, err
	}
	matched, rehash, err := s.Hasher.Verify(ctx, c.Password, u.PasswordHash())
	if err != nil {
		return Tokens{}, err
	}
	if !matched || !u.CanSignIn() {
		if err := s.record(ctx, u.ID(), activity.SignInFailed); err != nil {
			return Tokens{}, err
		}
		return Tokens{}, session.ErrInvalidCredentials
	}
	// The slow hashing happens before the transaction, which therefore
	// holds a database connection and the user's lock only briefly.
	var upgraded string
	if rehash {
		if upgraded, err = s.Hasher.Hash(ctx, c.Password); err != nil {
			return Tokens{}, err
		}
	}
	a, err := s.Apps.Get(ctx, c.AppID)
	if err != nil {
		return Tokens{}, err
	}
	now := s.Clock.Now()
	started, refresh := session.Start(uuid.NewV7(), c.AppID, u.ID(), now, s.Policy)
	started.SetDevice(c.Device)
	started.Seen(activity.ClientFrom(ctx), now)
	stored, err := s.store(ctx, started, a.LoginPolicy(), u.PasswordHash(), upgraded)
	if errors.Is(err, session.ErrSignInRejected) {
		// The refusal rolled the transaction back, and is recorded on its own.
		if err := s.record(ctx, u.ID(), activity.SignInRejected); err != nil {
			return Tokens{}, err
		}
	}
	if err != nil {
		return Tokens{}, err
	}
	return s.tokens(ctx, started, stored, refresh)
}

// store adds the session, and the upgraded hash if there is one, provided
// the user may still sign in with the password that matched verified, and
// ends the open sessions that the policy says the new one ends. It locks
// the user, so that a password reset either comes first and is seen here,
// or comes after and ends the session, and so that sign-ins of one user
// apply their policy one after another.
func (s *Service) store(ctx context.Context, started *session.Session, policy session.LoginPolicy, verified, upgraded string) (*user.User, error) {
	var current *user.User
	err := s.Tx.Tx(ctx, func(ctx context.Context) error {
		var err error
		current, err = s.Users.Lock(ctx, started.UserID())
		switch {
		case errors.Is(err, user.ErrNotFound):
			return session.ErrInvalidCredentials
		case err != nil:
			return err
		case current.PasswordHash() != verified:
			return errPasswordChanged
		case !current.CanSignIn():
			return session.ErrInvalidCredentials
		}
		if upgraded != "" {
			err = s.Users.Update(ctx, started.UserID(), func(u *user.User) error { return u.ChangePassword(upgraded) })
			if err != nil {
				return err
			}
		}
		if err := s.admit(ctx, started, policy); err != nil {
			return err
		}
		if err := s.Sessions.Add(ctx, started); err != nil {
			return err
		}
		return s.record(ctx, started.UserID(), activity.SignedIn)
	})
	return current, err
}

// admit ends the user's open sessions that the policy says the started one
// ends, or fails with session.ErrSignInRejected.
func (s *Service) admit(ctx context.Context, started *session.Session, policy session.LoginPolicy) error {
	now := started.CreatedAt()
	open, err := s.Sessions.OpenOfUser(ctx, started.UserID(), now)
	if err != nil {
		return err
	}
	endings, err := policy.Admit(open, started.Device())
	if err != nil {
		return err
	}
	for _, e := range endings {
		_, err := s.Sessions.End(ctx, started.UserID(), e.Session.ID(), now, e.Reason)
		if err != nil && !errors.Is(err, session.ErrNotFound) {
			return err
		}
	}
	return nil
}

func (s *Service) verifyDecoy(ctx context.Context, password string) error {
	decoy, err := s.decoyHash(ctx)
	if err != nil {
		return err
	}
	_, _, err = s.Hasher.Verify(ctx, password, decoy)
	return err
}

// decoyHash returns the decoy, hashing it if no call has managed to yet.
func (s *Service) decoyHash(ctx context.Context) (string, error) {
	s.decoyMu.Lock()
	defer s.decoyMu.Unlock()
	if s.decoy == "" {
		hash, err := s.Hasher.Hash(ctx, "ward decoy password")
		if err != nil {
			return "", err
		}
		s.decoy = hash
	}
	return s.decoy, nil
}
