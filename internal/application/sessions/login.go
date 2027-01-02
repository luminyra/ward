package sessions

import (
	"context"
	"errors"
	"slices"
	"time"
	"uuid"

	"github.com/luminyra/seal"
	"github.com/luminyra/veto"
	"github.com/luminyra/ward/internal/domain/activity"
	"github.com/luminyra/ward/internal/domain/app"
	"github.com/luminyra/ward/internal/domain/factor"
	"github.com/luminyra/ward/internal/domain/session"
	"github.com/luminyra/ward/internal/domain/user"
)

// errPasswordChanged means that the stored hash changed while the password
// was checked against it.
var errPasswordChanged = errors.New("password changed during sign-in")

// Credentials sign a user in to an app, from the device, which may be the
// zero Device.
type Credentials struct {
	AppID uuid.UUID
	// Identifier is an email address, a username or a phone number.
	Identifier string
	Password   string
	Device     session.Device
}

// failureFloor is the least time a failed sign-in takes. A wrong password
// is recorded against its account and an unknown address is not; the floor
// hides which happened.
const failureFloor = 250 * time.Millisecond

// Login starts a session on the device, ending such open sessions of the
// user in the app as its login policy says; see session.LoginPolicy.Admit. It
// fails with session.ErrInvalidCredentials for an unknown identifier and a
// wrong password alike, after the same time; with a *session.DisabledError,
// once the password matched, for a disabled account; and with
// session.ErrSignInRejected, once the password matched, when the policy
// refuses the sign-in. A temporary password that matched starts no session:
// for a sign-on the Tokens hold what NewPassword says, and otherwise Login
// fails with user.ErrPasswordTemporary. A malformed identifier or device is a validation error,
// which reveals nothing about accounts.
func (s *Service) Login(ctx context.Context, c Credentials) (Tokens, error) {
	id, idErr := user.ParseIdentifier(c.Identifier)
	if err := veto.All(
		idErr,
		veto.Field("password", c.Password, veto.Required),
		veto.Field("device", c.Device, session.Device.Validate),
	); err != nil {
		return Tokens{}, err
	}
	a, err := s.Apps.Get(ctx, c.AppID)
	if err == nil && !a.SignsIn(app.Password) {
		err = app.ErrMethodDisabled
	}
	if err != nil {
		return Tokens{}, err
	}
	wait := seal.TimingFloor(failureFloor)
	// Tries count against the account rather than what was typed, so that
	// each of its identifiers does not bring tries of its own.
	handle, err := s.handle(ctx, a.PoolID(), id)
	if err != nil {
		return Tokens{}, err
	}
	if err := s.Throttle.Allow(ctx, a, handle); err != nil {
		return Tokens{}, err
	}
	t, err := s.signInRetrying(ctx, c, a, id)
	if errors.Is(err, session.ErrInvalidCredentials) {
		if cut := wait(ctx); cut != nil {
			return Tokens{}, cut
		}
	}
	return t, err
}

// handle returns the handle of the pool's account that id names, or id when
// there is none.
func (s *Service) handle(ctx context.Context, poolID uuid.UUID, id user.Identifier) (user.Identifier, error) {
	u, err := s.Users.Find(ctx, poolID, id)
	if errors.Is(err, user.ErrNotFound) {
		return id, nil
	}
	if err != nil {
		return user.Identifier{}, err
	}
	return u.Handle(), nil
}

// signInRetrying is signIn, once more if the password changed meanwhile.
func (s *Service) signInRetrying(ctx context.Context, c Credentials, a *app.App, id user.Identifier) (Tokens, error) {
	// A hash that changes under the check is either another sign-in
	// upgrading it, after which the password still matches, or a new
	// password, after which it does not: checking once more tells.
	for range 2 {
		t, err := s.signIn(ctx, c, a, id)
		if !errors.Is(err, errPasswordChanged) {
			return t, err
		}
	}
	return Tokens{}, session.ErrInvalidCredentials
}

// signIn checks the password and, if it is still the user's when the
// session is stored, returns the session's tokens.
func (s *Service) signIn(ctx context.Context, c Credentials, a *app.App, id user.Identifier) (Tokens, error) {
	u, err := s.Users.Find(ctx, a.PoolID(), id)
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
		if matched {
			return Tokens{}, disabled(u)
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
	var newPassword string
	t, err := s.open(ctx, a, uuid.NewV7(), u.ID(), c.Device, firstFactor, func(ctx context.Context, current *user.User) (*user.User, error) {
		if current.PasswordHash() != u.PasswordHash() {
			return nil, errPasswordChanged
		}
		if current.PasswordTemporary() {
			if !isForSignOn(ctx) {
				return nil, user.ErrPasswordTemporary
			}
			var token *user.LinkToken
			token, newPassword = user.IssueLinkToken(current.ID(), user.ResetPassword, s.Clock.Now())
			return nil, s.Links.Replace(ctx, token)
		}
		if upgraded == "" {
			return current, nil
		}
		err := s.Users.Update(ctx, current.ID(), func(u *user.User) error {
			current = u
			return u.Rehash(upgraded)
		})
		return current, err
	})
	if err != nil || newPassword == "" {
		return t, err
	}
	return Tokens{NewPassword: newPassword}, nil
}

// factors tells open how much of the sign-in is done.
type factors int

const (
	// firstFactor: a password or a code was right; a user with a second
	// factor is asked for it.
	firstFactor factors = iota
	// bothFactors: the second was right too.
	bothFactors
)

// disabled is the error of a sign-in of the disabled user.
func disabled(u *user.User) error { return &session.DisabledError{Until: u.Disabling().Until} }

// open starts a session of the app, with the ID, for the user on the device and returns
// its tokens, ending the app's open sessions that its policy says the new one
// ends. It locks the user, so that a password reset either comes first and is
// seen by prepare, or comes after and ends the session, and so that sign-ins
// of one user apply the policy one after another. prepare accepts the user as
// found under the lock, or refuses, and returns them as they are to be, or
// none to keep what it did and start no session. What prepare refuses is told
// first, so that only who proved to be the user hears, by a
// *session.DisabledError, that the account is disabled. A user
// with a second factor still to give gets no session, only the sign-in held
// for VerifyFactor. In a context of ForSignOn the session is a sign-on, which
// no policy counts and which has no access token. shape, if given, changes
// the session before it is stored. Sign every token under the same lock so
// a signer failure rolls back the session and any replacements.
func (s *Service) open(ctx context.Context, a *app.App, id, userID uuid.UUID, device session.Device, done factors,
	prepare func(context.Context, *user.User) (*user.User, error), shape ...func(context.Context, *session.Session, *user.User) error) (Tokens, error) {
	now := s.Clock.Now()
	started, refresh := session.Start(id, a.ID(), userID, now, s.policyOf(a))
	started.SetDevice(device)
	started.Seen(activity.ClientFrom(ctx), now)
	signOn := isForSignOn(ctx)
	if signOn {
		started.MakeSignOn()
	}
	var (
		issued  Tokens
		current *user.User
		waiting *factor.Pending
	)
	err := s.Tx.Tx(ctx, func(ctx context.Context) error {
		waiting = nil
		found, err := s.Users.Lock(ctx, userID)
		switch {
		case errors.Is(err, user.ErrNotFound):
			return session.ErrInvalidCredentials
		case err != nil:
			return err
		}
		may := found.CanSignIn()
		if current, err = prepare(ctx, found); err != nil {
			return err
		}
		if !may {
			return disabled(found)
		}
		if current == nil {
			return nil
		}
		if done == firstFactor {
			if waiting, err = s.hold(ctx, a, current, device); waiting != nil || err != nil {
				return err
			}
		}
		// A sign-on is no app's session yet: the policy applies, and the
		// sign-in is recorded, when one is started from it.
		if signOn {
			return s.Sessions.Add(ctx, started)
		}
		for _, change := range shape {
			if err := change(ctx, started, current); err != nil {
				return err
			}
		}
		if err := s.admit(ctx, started, a.LoginPolicy()); err != nil {
			return err
		}
		if err := s.Sessions.Add(ctx, started); err != nil {
			return err
		}
		if err := s.record(ctx, userID, activity.SignedIn); err != nil {
			return err
		}
		issued, err = s.tokens(ctx, started, current, refresh)
		return err
	})
	if errors.Is(err, session.ErrSignInRejected) {
		// The refusal rolled the transaction back, and is recorded on its own.
		if err := s.record(ctx, userID, activity.SignInRejected); err != nil {
			return Tokens{}, err
		}
	}
	if err != nil || current == nil {
		return Tokens{}, err
	}
	if waiting != nil {
		return Tokens{SecondFactor: &SecondFactor{
			ChallengeID: waiting.ID(), Methods: []factor.Method{factor.AuthenticatorMethod, factor.RecoveryMethod}, ExpiresAt: waiting.ExpiresAt(),
		}}, nil
	}
	if signOn {
		return Tokens{RefreshToken: refresh, RefreshTokenExpiresAt: started.TokenExpiresAt()}, nil
	}
	return issued, nil
}

// admit ends the open sessions of the user in the app that its policy says the
// started one ends, or fails with session.ErrSignInRejected.
func (s *Service) admit(ctx context.Context, started *session.Session, policy session.LoginPolicy) error {
	now := started.CreatedAt()
	open, err := s.Sessions.OpenOfUser(ctx, started.UserID(), now)
	if err != nil {
		return err
	}
	endings, err := policy.Admit(alike(started, of(started.AppID(), open)), started.Device())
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

// of keeps the sessions that the app's login policy counts: those of the app,
// but for sign-ons. The sessions of a user run in every app of their pool.
func of(appID uuid.UUID, sessions []*session.Session) []*session.Session {
	return slices.DeleteFunc(sessions, func(s *session.Session) bool { return s.AppID() != appID || s.IsSignOn() })
}

// alike keeps the sessions that started may take the place of: a registered
// client's those of registered clients, and the app's own those of its own. An
// AI that signs in does not sign the browser out, nor the other way around.
func alike(started *session.Session, sessions []*session.Session) []*session.Session {
	none := uuid.UUID{}
	return slices.DeleteFunc(sessions, func(s *session.Session) bool { return (s.ClientID() == none) != (started.ClientID() == none) })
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
