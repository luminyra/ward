// Package proof hands an account to whoever proves the address or number that
// it was made with.
package proof

import (
	"context"
	"errors"
	"time"
	"uuid"

	"github.com/luminyra/ward/internal/domain/activity"
	"github.com/luminyra/ward/internal/domain/factor"
	"github.com/luminyra/ward/internal/domain/identity"
	"github.com/luminyra/ward/internal/domain/passkey"
	"github.com/luminyra/ward/internal/domain/session"
	"github.com/luminyra/ward/internal/domain/user"
	"github.com/luminyra/ward/pkg/clock"
)

// Sessions ends the sessions of a user; see session.Repository.
type Sessions interface {
	EndAllOfUser(ctx context.Context, userID, keep uuid.UUID, now time.Time, reason session.EndReason) ([]*session.Session, error)
}

// Links voids the links mailed to a user; see user.LinkTokenRepository.
type Links interface {
	DeleteAllOfUser(ctx context.Context, userID uuid.UUID) error
}

// Taker takes accounts over. Every field is required.
type Taker struct {
	Users      user.Repository
	Factors    factor.Repository
	Passkeys   passkey.Repository
	Identities identity.Repository
	Sessions   Sessions
	Links      Links
	Events     activity.Repository
	Clock      clock.Clock
}

// Take marks id, an identifier of the account that nobody had proven, as
// verified, and removes every way in that the account had, since someone else
// may have set them: the password with its sessions and mailed links, the
// second factor, passkeys and identities. Call it under the user's lock.
func (t Taker) Take(ctx context.Context, u *user.User, id user.Identifier) (*user.User, error) {
	now := t.Clock.Now()
	var removed bool
	err := t.Users.Update(ctx, u.ID(), func(current *user.User) error {
		removed = current.Prove(id, now)
		u = current
		return nil
	})
	if err != nil {
		return nil, err
	}
	var happened []activity.Kind
	switch err := t.Factors.Remove(ctx, u.ID()); {
	case err == nil:
		happened = append(happened, activity.TOTPDisabled)
	case !errors.Is(err, factor.ErrNotEnrolled):
		return nil, err
	}
	switch n, err := t.Passkeys.DeleteAllOfUser(ctx, u.ID()); {
	case err != nil:
		return nil, err
	case n > 0:
		happened = append(happened, activity.PasskeyRemoved)
	}
	switch n, err := t.Identities.DeleteAllOfUser(ctx, u.ID()); {
	case err != nil:
		return nil, err
	case n > 0:
		happened = append(happened, activity.IdentityRemoved)
	}
	if id.Kind() == user.EmailKind {
		happened = append(happened, activity.EmailVerified)
	}
	if removed {
		if _, err := t.Sessions.EndAllOfUser(ctx, u.ID(), uuid.UUID{}, now, session.PasswordRemoved); err != nil {
			return nil, err
		}
		if err := t.Links.DeleteAllOfUser(ctx, u.ID()); err != nil {
			return nil, err
		}
		happened = append(happened, activity.PasswordRemoved)
	}
	for _, kind := range happened {
		if err := t.Events.Add(ctx, activity.NewEvent(ctx, u.ID(), kind, now)); err != nil {
			return nil, err
		}
	}
	return u, nil
}
