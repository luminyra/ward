package sessions

import (
	"context"
	"crypto/rand"
	"errors"
	"strings"
	"uuid"

	"github.com/luminyra/ward/internal/application/admission"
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
	InviteCode string
	AppID      uuid.UUID
	Identity   identity.External
	Device     session.Device
	// ExistingOnly makes no account: the person is signing in to theirs.
	ExistingOnly bool
}

// SignInWithIdentity signs in the account that whom a provider signed in is
// linked to, asking for its second factor as Login does. A new person with a
// verified address that no account has gets an account, if the app signs up
// email addresses. Otherwise it fails with ErrNotLinked: an account that has
// the address is not given the identity, since only its owner signing in to
// it says they are the same person. It fails as
// Login does for a disabled account and when the policy refuses.
func (s *Service) SignInWithIdentity(ctx context.Context, c IdentityCredentials) (Tokens, error) {
	e := c.Identity
	a, err := s.Apps.Get(ctx, c.AppID)
	if err != nil {
		return Tokens{}, err
	}
	linked, err := identity.Find(ctx, s.Identities, a.PoolID(), e)
	if errors.Is(err, identity.ErrNotFound) {
		if c.ExistingOnly {
			return Tokens{}, ErrNotLinked
		}
		linked, err = s.signUpWith(ctx, a, e, c.InviteCode)
	}
	if err != nil {
		return Tokens{}, err
	}
	return s.signInLinked(ctx, a, linked.UserID, e, c.Device)
}

// signInLinked opens a session of the user whom the identity is linked to.
func (s *Service) signInLinked(ctx context.Context, a *app.App, userID uuid.UUID, e identity.External, device session.Device) (Tokens, error) {
	return s.open(ctx, a, uuid.NewV7(), userID, device, firstFactor, func(ctx context.Context, current *user.User) (*user.User, error) {
		// Again, under the user's lock: they may have unlinked it meanwhile.
		held, err := identity.Find(ctx, s.Identities, a.PoolID(), e)
		if errors.Is(err, identity.ErrNotFound) || err == nil && held.UserID != current.ID() {
			return nil, session.ErrInvalidCredentials
		}
		if err != nil {
			return nil, err
		}
		return current, identity.Remember(ctx, s.Identities, held, e)
	})
}

// SignUpWithIdentity makes a new account for whom a provider that signs up
// people without an address, WeChat, says signed in, at their asking, and
// signs it in. The account's only identifier is a username that ward makes
// up, which the user may change; it has no password. It fails with
// ErrNotLinked if the provider makes no such accounts, and signs in the
// account that has the identity if one does by now.
func (s *Service) SignUpWithIdentity(ctx context.Context, c IdentityCredentials) (Tokens, error) {
	e := c.Identity
	a, err := s.Apps.Get(ctx, c.AppID)
	if err != nil {
		return Tokens{}, err
	}
	p, ok := a.Provider(e.Provider)
	if !ok || !p.SignsUpWithoutAddress() || p.Issuer != e.Issuer {
		return Tokens{}, ErrNotLinked
	}
	linked, err := identity.Find(ctx, s.Identities, a.PoolID(), e)
	if errors.Is(err, identity.ErrNotFound) {
		linked, err = s.addAccount(ctx, a, e, nil, c.InviteCode)
	}
	if err != nil {
		return Tokens{}, err
	}
	return s.signInLinked(ctx, a, linked.UserID, e, c.Device)
}

// madeUpUsername is a username for an account that has no identifier of its
// own: one of those that the policy gives, or else wx_ and twelve random
// letters and digits.
func madeUpUsername(p user.UsernamePolicy) (user.Identifier, error) {
	if p.GivenPrefix != "" {
		return p.MakeUp()
	}
	return user.ParseUsername("wx_" + strings.ToLower(rand.Text()[:12]))
}

// signUpWith makes an account for someone a provider knows and ward does not.
func (s *Service) signUpWith(ctx context.Context, a *app.App, e identity.External, invite string) (*identity.Identity, error) {
	email, err := user.ParseEmail(e.Email)
	if err != nil || !e.EmailVerified || !a.SignsUp(user.EmailKind) {
		return nil, ErrNotLinked
	}
	return s.addAccount(ctx, a, e, &email, invite)
}

// addAccount makes an account of the address, with a username if the pool
// gives them, or of a made-up username without an address, linked to the
// identity. If the same person signed up a moment ago, it returns their
// identity.
func (s *Service) addAccount(ctx context.Context, a *app.App, e identity.External, email *user.Email, invite string) (*identity.Identity, error) {
	now := s.Clock.Now()
	claim := user.Claim{}
	if email != nil {
		claim = user.Claim{Identifier: email.Identifier(), VerifiedAt: &now}
	}
	// A made-up username that is taken, held or reserved is made up again.
	for range 3 {
		if email == nil {
			name, err := madeUpUsername(a.UsernamePolicy())
			if err != nil {
				return nil, err
			}
			if a.UsernamePolicy().Reserves(name) {
				continue
			}
			claim = user.Claim{Identifier: name}
		}
		u, err := user.Import(uuid.NewV7(), a.PoolID(), []user.Claim{claim}, "", "", now)
		if err != nil {
			return nil, err
		}
		if err := user.GiveUsername(ctx, s.Users, u, a.UsernamePolicy()); err != nil {
			return nil, err
		}
		_ = u.Rename(e.Name) // one that ward cannot keep is left out
		if picture, err := user.ParsePicture(e.Picture); err == nil {
			u.SetPicture(picture)
		}
		linked := identity.New(u.ID(), a.PoolID(), e, now)
		err = s.addLinked(ctx, a, invite, u, linked)
		if email == nil && errors.Is(err, user.ErrUsernameTaken) {
			continue
		}
		return s.added(ctx, a, e, linked, err)
	}
	return nil, user.ErrUsernameTaken
}

func (s *Service) addLinked(ctx context.Context, a *app.App, invite string, u *user.User, linked *identity.Identity) error {
	// A made-up username differs with each try; the provider's subject stays.
	holder := linked.Issuer + " " + linked.Subject
	return admission.Create(ctx, s.Tx, s.Invitations, admission.SignUp{App: a, Code: invite, UserID: u.ID(), Holder: holder}, func(ctx context.Context) error {
		if err := s.Users.Add(ctx, u); err != nil {
			return err
		}
		if err := s.Identities.Add(ctx, linked); err != nil {
			return err
		}
		return s.record(ctx, u.ID(), activity.Registered)
	})
}

// added is the identity of an account that addLinked made, or, if err says
// that another has it, that one's.
func (s *Service) added(ctx context.Context, a *app.App, e identity.External, linked *identity.Identity, err error) (*identity.Identity, error) {
	switch {
	case errors.Is(err, user.ErrEmailTaken) || errors.Is(err, identity.ErrTaken):
		// An account has the address, or the same person signed up in another
		// browser a moment ago.
		found, err := identity.Find(ctx, s.Identities, a.PoolID(), e)
		if errors.Is(err, identity.ErrNotFound) {
			return nil, ErrNotLinked
		}
		return found, err
	case err != nil:
		return nil, err
	}
	return linked, nil
}
