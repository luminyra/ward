package sessions

import (
	"context"
	"errors"
	"uuid"

	"github.com/luminyra/ward/internal/domain/activity"
	"github.com/luminyra/ward/internal/domain/app"
	"github.com/luminyra/ward/internal/domain/identity"
	"github.com/luminyra/ward/internal/domain/session"
	"github.com/luminyra/ward/internal/domain/user"
)

// ErrNotLinked reports that no account is linked to whom a provider signed
// in, and that none was made for them.
var ErrNotLinked = errors.New("sessions: no account is linked to the identity")

// IdentityCredentials sign in whom a provider says signed in, from the
// device, which may be the zero Device.
type IdentityCredentials struct {
	AppID    uuid.UUID
	Identity identity.External
	Device   session.Device
	// ExistingOnly makes no account: the person is signing in to theirs.
	ExistingOnly bool
}

// SignInWithIdentity signs in the account that whom a provider signed in is
// linked to, asking for its second factor as Login does. A new person with a
// verified address that no account has gets an account, if the app signs up
// email addresses. Otherwise it fails with ErrNotLinked: an account that has
// the address is not given the identity, since only its owner signing in to
// it says they are the same person. It fails with
// session.ErrInvalidCredentials for a disabled account, and as Login does
// when the policy refuses.
func (s *Service) SignInWithIdentity(ctx context.Context, c IdentityCredentials) (Tokens, error) {
	e := c.Identity
	a, err := s.Apps.Get(ctx, c.AppID)
	if err != nil {
		return Tokens{}, err
	}
	linked, err := s.Identities.Find(ctx, a.PoolID(), e.Issuer, e.Subject)
	if errors.Is(err, identity.ErrNotFound) {
		if c.ExistingOnly {
			return Tokens{}, ErrNotLinked
		}
		linked, err = s.signUpWith(ctx, a, e)
	}
	if err != nil {
		return Tokens{}, err
	}
	return s.open(ctx, a, uuid.NewV7(), linked.UserID, c.Device, firstFactor, func(ctx context.Context, current *user.User) (*user.User, error) {
		// Again, under the user's lock: they may have unlinked it meanwhile.
		held, err := s.Identities.Find(ctx, a.PoolID(), e.Issuer, e.Subject)
		if errors.Is(err, identity.ErrNotFound) || err == nil && held.UserID != current.ID() {
			return nil, session.ErrInvalidCredentials
		}
		return current, err
	})
}

// signUpWith makes an account for someone a provider knows and ward does not.
func (s *Service) signUpWith(ctx context.Context, a *app.App, e identity.External) (*identity.Identity, error) {
	email, err := user.ParseEmail(e.Email)
	if err != nil || !e.EmailVerified || !a.SignsUp(user.EmailKind) {
		return nil, ErrNotLinked
	}
	now := s.Clock.Now()
	u, err := user.Import(uuid.NewV7(), a.PoolID(), []user.Claim{{Identifier: email.Identifier(), VerifiedAt: &now}}, "", "", now)
	if err != nil {
		return nil, err
	}
	_ = u.Rename(e.Name) // one that ward cannot keep is left out
	linked := identity.New(u.ID(), a.PoolID(), e, now)
	err = s.Tx.Tx(ctx, func(ctx context.Context) error {
		if err := s.Users.Add(ctx, u); err != nil {
			return err
		}
		if err := s.Identities.Add(ctx, linked); err != nil {
			return err
		}
		return s.record(ctx, u.ID(), activity.Registered)
	})
	switch {
	case errors.Is(err, user.ErrEmailTaken) || errors.Is(err, identity.ErrTaken):
		// An account has the address, or the same person signed up in another
		// browser a moment ago.
		found, err := s.Identities.Find(ctx, a.PoolID(), e.Issuer, e.Subject)
		if errors.Is(err, identity.ErrNotFound) {
			return nil, ErrNotLinked
		}
		return found, err
	case err != nil:
		return nil, err
	}
	return linked, nil
}
