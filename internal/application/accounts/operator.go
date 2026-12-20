package accounts

import (
	"context"
	"strconv"
	"sync"
	"time"
	"uuid"

	"github.com/luminyra/veto"
	"github.com/luminyra/ward/internal/application/usecase"
	"github.com/luminyra/ward/internal/domain/activity"
	"github.com/luminyra/ward/internal/domain/app"
	"github.com/luminyra/ward/internal/domain/factor"
	"github.com/luminyra/ward/internal/domain/identity"
	"github.com/luminyra/ward/internal/domain/passkey"
	"github.com/luminyra/ward/internal/domain/user"
	"github.com/luminyra/ward/pkg/clock"
	"github.com/luminyra/ward/pkg/page"
	"github.com/luminyra/writ"
)

// Operator is what the operator, and an app's backend reading, do with the
// accounts of an app's users. A user of another pool is not found. All
// fields but Layers are required.
//
// Each change is a writ command in a file of its own (create_user.go,
// disable_user.go, ...), built once in usecase.Chain's layers, so that it
// runs in one transaction of Tx; the methods that change something run
// them. Reads call the repositories directly.
type Operator struct {
	Users    user.Repository
	Apps     app.Repository
	Sessions Sessions
	Tokens   user.LinkTokenRepository
	Events   activity.Repository
	Factors  factor.Repository
	Passkeys passkey.Repository
	// Identities link users to the providers they sign in with.
	Identities identity.Repository
	Pending    PendingSignIns
	Mailer     Mailer
	Hashes     Hashes
	Tx         Transactor
	Clock      clock.Clock
	// Layers are the outermost layers of every command, such as otelwrit's
	// middleware and usecase.Log; nil adds none.
	Layers []writ.Layer

	once sync.Once
	cmd  operatorCommands
}

type operatorCommands struct {
	createUser     writ.Command[CreateUser, *user.User]
	disableUser    writ.Command[DisableUser, *user.User]
	enableUser     writ.Command[EnableUser, *user.User]
	resetFactors   writ.Command[ResetFactors, *user.User]
	deleteUser     writ.Command[DeleteUser, struct{}]
	importIdentity writ.Command[ImportIdentity, *identity.Identity]
}

// commands builds the commands on first use, once the fields are set.
func (o *Operator) commands() *operatorCommands {
	o.once.Do(func() {
		layers := usecase.Chain(o.Layers, o.Tx)
		o.cmd = operatorCommands{
			createUser:     writ.NewCommand("accounts.CreateUser", createUser{o}, layers...),
			disableUser:    writ.NewCommand("accounts.DisableUser", disableUser{o}, layers...),
			enableUser:     writ.NewCommand("accounts.EnableUser", enableUser{o}, layers...),
			resetFactors:   writ.NewCommand("accounts.ResetFactors", resetFactors{o}, layers...),
			deleteUser:     writ.NewCommand("accounts.DeleteUser", deleteUser{o}, layers...),
			importIdentity: writ.NewCommand("accounts.ImportIdentity", importIdentity{o}, layers...),
		}
	})
	return &o.cmd
}

// Hashes tells which password hashes made elsewhere ward can check.
type Hashes interface {
	Supported(encoded string) bool
}

// NewUser is an account the operator creates, such as one moved from
// another system. It has at least one identifier.
type NewUser struct {
	AppID         uuid.UUID
	Email         string
	Username      string
	Phone         string
	DisplayName   string
	EmailVerified bool
	PhoneVerified bool
	// PasswordHash, unless empty, is a hash of the user's password that
	// Hashes supports. A user without one sets a password by resetting it.
	PasswordHash string
	// Identities are providers' accounts the user signed in with, which
	// sign in to the new account; see Operator.ImportIdentity.
	Identities []ImportedIdentity
}

// claims reads the identifiers of n, verified at now where n says they are.
func (n NewUser) claims(now time.Time) ([]user.Claim, error) {
	var (
		claims []user.Claim
		errs   []error
	)
	add := func(id user.Identifier, verified bool, err error) {
		c := user.Claim{Identifier: id}
		if verified {
			c.VerifiedAt = &now
		}
		claims, errs = append(claims, c), append(errs, err)
	}
	// An account with no identifier is asked for an address.
	if n.Email != "" || n.Username == "" && n.Phone == "" {
		email, err := user.ParseEmail(n.Email)
		add(email.Identifier(), n.EmailVerified, err)
	}
	if n.Username != "" {
		id, err := user.ParseUsername(n.Username)
		add(id, false, err)
	}
	if n.Phone != "" {
		id, err := user.ParsePhone(n.Phone)
		add(id, n.PhoneVerified, err)
	}
	return claims, veto.All(errs...)
}

// Create stores a NewUser in the app's pool and mails nothing. It fails with
// app.ErrNotFound for an unknown app, the errors of user.Repository.Add for an
// identifier that has an account, and reports invalid fields as a validation
// error.
func (o *Operator) Create(ctx context.Context, n NewUser) (*user.User, error) {
	return o.commands().createUser.Handle(ctx, CreateUser{User: n})
}

// identities are those of n for the user, checked against the app.
func (n NewUser) identities(a *app.App, userID uuid.UUID) ([]*identity.Identity, error) {
	if err := veto.Field("identities", n.Identities, veto.MaxItems[ImportedIdentity](identity.MaxPerUser)); err != nil {
		return nil, err
	}
	var (
		linked []*identity.Identity
		errs   []error
	)
	for k, i := range n.Identities {
		one, err := i.identity(a, userID, "identities["+strconv.Itoa(k)+"]")
		linked, errs = append(linked, one), append(errs, err)
	}
	return linked, veto.All(errs...)
}

// UserQuery selects a page of an app's users.
type UserQuery struct {
	AppID uuid.UUID
	// Identifier, unless empty, selects the user with it.
	Identifier string
	// Size is at most how many users, 50 when zero and never more than 200.
	Size int
	// After is the last user of the previous page, or zero.
	After uuid.UUID
}

// List returns a page of the users of the app's pool, oldest first, and the
// After of the next page, which is zero on the last. It fails with
// app.ErrNotFound for an unknown app.
func (o *Operator) List(ctx context.Context, q UserQuery) ([]*user.User, uuid.UUID, error) {
	var id user.Identifier
	if q.Identifier != "" {
		var err error
		if id, err = user.ParseIdentifier(q.Identifier); err != nil {
			return nil, uuid.UUID{}, err
		}
	}
	a, err := o.Apps.Get(ctx, q.AppID)
	if err != nil {
		return nil, uuid.UUID{}, err
	}
	return page.Fetch(q.Size, (*user.User).ID, func(limit int) ([]*user.User, error) {
		return o.Users.List(ctx, a.PoolID(), user.Page{After: q.After, Identifier: id, Limit: limit})
	})
}

// Get returns the user of the app's pool, or user.ErrNotFound.
func (o *Operator) Get(ctx context.Context, appID, userID uuid.UUID) (*user.User, error) {
	a, err := o.Apps.Get(ctx, appID)
	if err != nil {
		return nil, err
	}
	u, err := o.Users.Get(ctx, userID)
	if err != nil {
		return nil, err
	}
	if u.PoolID() != a.PoolID() {
		return nil, user.ErrNotFound
	}
	return u, nil
}

// Disable stops the user signing in, ends their sessions and voids their
// mailed links.
func (o *Operator) Disable(ctx context.Context, appID, userID uuid.UUID) (*user.User, error) {
	return o.commands().disableUser.Handle(ctx, DisableUser{AppID: appID, UserID: userID})
}

// Enable lets a disabled user sign in again.
func (o *Operator) Enable(ctx context.Context, appID, userID uuid.UUID) (*user.User, error) {
	return o.commands().enableUser.Handle(ctx, EnableUser{AppID: appID, UserID: userID})
}

// ResetFactors turns the user's second factor off, removes their passkeys and
// disconnects their providers, as for one who lost their devices or recovery
// codes, or whose account another may have used, and mails them of it. Their
// sessions stay, and an account with none of these is left as it is.
func (o *Operator) ResetFactors(ctx context.Context, appID, userID uuid.UUID) (*user.User, error) {
	return o.commands().resetFactors.Handle(ctx, ResetFactors{AppID: appID, UserID: userID})
}

// change applies fn to the app's user, in the transaction of the command.
func (o *Operator) change(ctx context.Context, appID, userID uuid.UUID, fn func(context.Context, *user.User) error) (*user.User, error) {
	a, err := o.Apps.Get(ctx, appID)
	if err != nil {
		return nil, err
	}
	var changed *user.User
	err = o.Users.Update(ctx, userID, func(u *user.User) error {
		if u.PoolID() != a.PoolID() {
			return user.ErrNotFound
		}
		changed = u
		return fn(ctx, u)
	})
	if err != nil {
		return nil, err
	}
	return changed, nil
}

// Delete removes the app's user with their sessions for good, from every app
// of the pool.
func (o *Operator) Delete(ctx context.Context, appID, userID uuid.UUID) error {
	_, err := o.commands().deleteUser.Handle(ctx, DeleteUser{AppID: appID, UserID: userID})
	return err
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
