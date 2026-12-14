package accounts

import (
	"context"
	"uuid"

	"github.com/luminyra/veto"
	"github.com/luminyra/ward/internal/domain/activity"
	"github.com/luminyra/ward/internal/domain/app"
	"github.com/luminyra/ward/internal/domain/session"
	"github.com/luminyra/ward/internal/domain/user"
	"github.com/luminyra/ward/pkg/clock"
	"github.com/luminyra/ward/pkg/page"
)

// Operator is what the operator, and an app's backend reading, do with the
// accounts of an app's users. A user of another app is not found. All
// fields are required.
type Operator struct {
	Users    user.Repository
	Apps     app.Repository
	Sessions Sessions
	Tokens   user.LinkTokenRepository
	Events   activity.Repository
	Hashes   Hashes
	Tx       Transactor
	Clock    clock.Clock
}

// Hashes tells which password hashes made elsewhere ward can check.
type Hashes interface {
	Supported(encoded string) bool
}

// NewUser is an account the operator creates, such as one moved from
// another system.
type NewUser struct {
	AppID         uuid.UUID
	Email         string
	DisplayName   string
	EmailVerified bool
	// PasswordHash, unless empty, is a hash of the user's password that
	// Hashes supports. A user without one sets a password by resetting it.
	PasswordHash string
}

// Create stores a NewUser and mails nothing. It fails with app.ErrNotFound
// for an unknown app, user.ErrEmailTaken when the address has an account,
// and reports invalid fields as a validation error.
func (o *Operator) Create(ctx context.Context, n NewUser) (*user.User, error) {
	email, emailErr := user.ParseEmail(n.Email)
	var hashErr error
	if n.PasswordHash != "" {
		hashErr = veto.Field("password_hash", n.PasswordHash, veto.NewRule("UNSUPPORTED_HASH",
			"must be an Argon2id hash with m up to 131072 and t and p up to 16, or a bcrypt hash of cost 4 to 14", o.Hashes.Supported))
	}
	if err := veto.All(emailErr, hashErr); err != nil {
		return nil, err
	}
	if _, err := o.Apps.Get(ctx, n.AppID); err != nil {
		return nil, err
	}
	u, err := user.Import(uuid.NewV7(), n.AppID, email, n.DisplayName, n.PasswordHash, n.EmailVerified, o.Clock.Now())
	if err != nil {
		return nil, err
	}
	err = o.Tx.Tx(ctx, func(ctx context.Context) error {
		if err := o.Users.Add(ctx, u); err != nil {
			return err
		}
		return o.record(ctx, u.ID(), activity.Created)
	})
	if err != nil {
		return nil, err
	}
	return u, nil
}

// UserQuery selects a page of an app's users.
type UserQuery struct {
	AppID uuid.UUID
	// Email, unless empty, selects the user with the address.
	Email string
	// Size is at most how many users, 50 when zero and never more than 200.
	Size int
	// After is the last user of the previous page, or zero.
	After uuid.UUID
}

// List returns a page of the app's users, oldest first, and the After of the
// next page, which is zero on the last. It fails with app.ErrNotFound for an
// unknown app.
func (o *Operator) List(ctx context.Context, q UserQuery) ([]*user.User, uuid.UUID, error) {
	if _, err := o.Apps.Get(ctx, q.AppID); err != nil {
		return nil, uuid.UUID{}, err
	}
	return page.Fetch(q.Size, (*user.User).ID, func(limit int) ([]*user.User, error) {
		return o.Users.List(ctx, q.AppID, user.Page{After: q.After, Email: q.Email, Limit: limit})
	})
}

// Get returns the app's user, or user.ErrNotFound.
func (o *Operator) Get(ctx context.Context, appID, userID uuid.UUID) (*user.User, error) {
	u, err := o.Users.Get(ctx, userID)
	if err != nil {
		return nil, err
	}
	if u.AppID() != appID {
		return nil, user.ErrNotFound
	}
	return u, nil
}

// Disable stops the user signing in, ends their sessions and voids their
// mailed links.
func (o *Operator) Disable(ctx context.Context, appID, userID uuid.UUID) (*user.User, error) {
	return o.change(ctx, appID, userID, func(ctx context.Context, u *user.User) error {
		u.Disable()
		if err := o.record(ctx, userID, activity.Disabled); err != nil {
			return err
		}
		return revoke(ctx, o.Sessions, o.Tokens, userID, uuid.UUID{}, o.Clock.Now(), session.UserDisabled)
	})
}

// Enable lets a disabled user sign in again.
func (o *Operator) Enable(ctx context.Context, appID, userID uuid.UUID) (*user.User, error) {
	return o.change(ctx, appID, userID, func(ctx context.Context, u *user.User) error {
		u.Enable()
		return o.record(ctx, userID, activity.Enabled)
	})
}

// change applies fn to the app's user in one transaction.
func (o *Operator) change(ctx context.Context, appID, userID uuid.UUID, fn func(context.Context, *user.User) error) (*user.User, error) {
	var changed *user.User
	err := o.Tx.Tx(ctx, func(ctx context.Context) error {
		return o.Users.Update(ctx, userID, func(u *user.User) error {
			if u.AppID() != appID {
				return user.ErrNotFound
			}
			changed = u
			return fn(ctx, u)
		})
	})
	if err != nil {
		return nil, err
	}
	return changed, nil
}

// Delete removes the app's user with their sessions for good.
func (o *Operator) Delete(ctx context.Context, appID, userID uuid.UUID) error {
	if _, err := o.Get(ctx, appID, userID); err != nil {
		return err
	}
	return o.Tx.Tx(ctx, func(ctx context.Context) error {
		// The lock keeps a sign-in from adding a session that would go
		// with the user untold.
		if _, err := o.Users.Lock(ctx, userID); err != nil {
			return err
		}
		// The sessions go with the user; ending them first tells of it.
		if _, err := o.Sessions.EndAllOfDeleted(ctx, userID, o.Clock.Now()); err != nil {
			return err
		}
		return o.Users.Delete(ctx, userID)
	})
}

// History returns a page of what happened to the app's user, newest first,
// and the before of the next page.
func (o *Operator) History(ctx context.Context, appID, userID, before uuid.UUID, size int) ([]*activity.Event, uuid.UUID, error) {
	if _, err := o.Get(ctx, appID, userID); err != nil {
		return nil, uuid.UUID{}, err
	}
	return activity.List(ctx, o.Events, userID, before, size)
}

// record stores what the operator did to the user. It carries no address or
// User-Agent: they would be the operator's, and the user reads these events.
func (o *Operator) record(ctx context.Context, userID uuid.UUID, kind activity.Kind) error {
	event := activity.NewEvent(ctx, userID, kind, o.Clock.Now())
	event.Client = activity.Client{}
	return o.Events.Add(ctx, event)
}
