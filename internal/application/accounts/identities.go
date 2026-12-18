package accounts

import (
	"context"
	"errors"
	"uuid"

	"github.com/luminyra/ward/internal/domain/activity"
	"github.com/luminyra/ward/internal/domain/identity"
	"github.com/luminyra/ward/internal/domain/session"
	"github.com/luminyra/ward/internal/domain/user"
)

// ListIdentities returns the providers' accounts that sign in to the
// caller's, oldest first.
func (s *Service) ListIdentities(ctx context.Context, who session.Identity) ([]*identity.Identity, error) {
	return s.Identities.OfUser(ctx, who.UserID)
}

// LinkIdentity connects whom a provider signed in to the account of a user
// who has just signed in to ward's login page or confirmed there that they
// mean to, and mails a notice. It is no error if it is connected already. It
// fails with identity.ErrTaken if another account is, with identity.ErrTooMany,
// and as BeginPasskey does for an account that may not be its owner's yet.
func (s *Service) LinkIdentity(ctx context.Context, appID, userID uuid.UUID, e identity.External) error {
	a, err := s.Apps.Get(ctx, appID)
	if err != nil {
		return err
	}
	return s.Tx.Tx(ctx, func(ctx context.Context) error {
		u, err := s.Users.Lock(ctx, userID)
		if err != nil {
			return err
		}
		if u.PoolID() != a.PoolID() || !u.CanSignIn() {
			return user.ErrNotFound
		}
		held, err := identity.Find(ctx, s.Identities, a.PoolID(), e)
		switch {
		case err == nil && held.UserID == userID:
			return identity.Remember(ctx, s.Identities, held, e)
		case err == nil:
			return identity.ErrTaken
		case !errors.Is(err, identity.ErrNotFound):
			return err
		}
		if err := proven(u); err != nil {
			return err
		}
		have, err := s.Identities.OfUser(ctx, userID)
		if err != nil {
			return err
		}
		if len(have) >= identity.MaxPerUser {
			return identity.ErrTooMany
		}
		if err := s.Identities.Add(ctx, identity.New(userID, a.PoolID(), e, s.Clock.Now())); err != nil {
			return err
		}
		if err := s.record(ctx, userID, activity.IdentityLinked); err != nil {
			return err
		}
		return s.notify(ctx, a, IdentityLinkedMail, u.Email())
	})
}

// RemoveIdentity disconnects a provider's account, so that it signs in no
// more, and mails a notice. The caller confirms it as for SetUsername. It
// fails with identity.ErrNotFound.
func (s *Service) RemoveIdentity(ctx context.Context, who session.Identity, identityID, password string) error {
	id, err := uuid.Parse(identityID)
	if err != nil {
		return identity.ErrNotFound
	}
	u, err := s.sensitive(ctx, who, password)
	if err != nil {
		return err
	}
	a, err := s.Apps.Get(ctx, who.AppID)
	if err != nil {
		return err
	}
	return s.confirmed(ctx, who, u, func(ctx context.Context, current *user.User) error {
		if err := s.Identities.Delete(ctx, current.ID(), id); err != nil {
			return err
		}
		if err := s.record(ctx, current.ID(), activity.IdentityRemoved); err != nil {
			return err
		}
		return s.notify(ctx, a, IdentityRemovedMail, current.Email())
	})
}

// Handle is what the account of the user is best known by, for them to tell
// which one a page is about.
func (s *Service) Handle(ctx context.Context, userID uuid.UUID) (string, error) {
	u, err := s.Users.Get(ctx, userID)
	if err != nil {
		return "", err
	}
	return u.Handle().String(), nil
}
