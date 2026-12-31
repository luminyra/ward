package apps

import (
	"context"
	"slices"
	"uuid"

	"github.com/luminyra/veto"
	"github.com/luminyra/ward/internal/domain/app"
	"github.com/luminyra/ward/internal/domain/session"
	"github.com/luminyra/ward/internal/domain/user"
)

// The commands that change one setting of an app share a handler, which
// applies the change to the app as it is stored, then makes the cache
// forget the app.

// appChange is the input of a command that changes the app ID.
type appChange interface {
	appID() uuid.UUID
	apply(a *app.App) error
}

type updateApp[C appChange] struct{ m *Manager }

func (h updateApp[C]) Handle(ctx context.Context, c C) (*app.App, error) {
	if _, ok := any(c).(SetAllowedOrigins); ok {
		defer h.m.Cache.ForgetOrigins()
	}
	return h.m.update(ctx, c.appID(), c.apply)
}

// SetSignUp replaces the kinds of identifier a new account of the app ID
// may be made with by Kinds, and, unless empty, the policy of its pool by
// Admission.
type SetSignUp struct {
	ID        uuid.UUID
	Kinds     []user.Kind
	Admission string
}

func (c SetSignUp) appID() uuid.UUID { return c.ID }
func (c SetSignUp) apply(a *app.App) error {
	if c.Admission != "" {
		if err := a.SetAdmission(c.Admission); err != nil {
			return err
		}
	}
	return a.SetSignUp(c.Kinds)
}

type setSignUp struct{ m *Manager }

func (h setSignUp) Handle(ctx context.Context, c SetSignUp) (*app.App, error) {
	if c.Admission == "" {
		return h.m.update(ctx, c.ID, c.apply)
	}
	// The policy is that of every app of the pool.
	pool, err := h.m.poolOf(ctx, c.ID)
	if err != nil {
		return nil, err
	}
	for _, a := range pool {
		if c.Admission == app.InviteOnly && a.Admission() != app.InviteOnly && (a.ID() == c.ID || a.TakesSignUps()) && !h.m.Invites.Configured(a.ID()) {
			return nil, veto.Field("admission", c.Admission, func(string) error {
				return veto.FailParams("NO_INVITATION_KEY", "needs a Beacon invitation key for the app "+a.ID().String()+" in ward's configuration",
					map[string]any{"app": a.ID().String()})
			})
		}
	}
	return h.m.updatePool(ctx, pool, c)
}

// SetUsernamePolicy replaces how the users of the app ID's pool may choose
// usernames by Policy.
type SetUsernamePolicy struct {
	ID     uuid.UUID
	Policy user.UsernamePolicy
}

func (c SetUsernamePolicy) appID() uuid.UUID       { return c.ID }
func (c SetUsernamePolicy) apply(a *app.App) error { return a.SetUsernamePolicy(c.Policy) }

type setUsernamePolicy struct{ m *Manager }

func (h setUsernamePolicy) Handle(ctx context.Context, c SetUsernamePolicy) (*app.App, error) {
	pool, err := h.m.poolOf(ctx, c.ID)
	if err != nil {
		return nil, err
	}
	return h.m.updatePool(ctx, pool, c)
}

// updatePool applies a change of what the apps of a pool share, making the
// cache forget them all.
func (m *Manager) updatePool(ctx context.Context, pool []*app.App, c appChange) (*app.App, error) {
	defer func() {
		for _, a := range pool {
			if a.ID() != c.appID() {
				m.Cache.ForgetApp(a.ID())
			}
		}
	}()
	return m.update(ctx, c.appID(), c.apply)
}

// poolOf returns the app and those that share its users.
func (m *Manager) poolOf(ctx context.Context, id uuid.UUID) ([]*app.App, error) {
	a, err := m.Reads.AppByID(ctx, id)
	if err != nil {
		return nil, err
	}
	all, err := m.Reads.AllApps(ctx)
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(all, func(other *app.App) bool { return other.PoolID() != a.PoolID() }), nil
}

// SetDeviceLogin says whether users of the app ID may sign in by approving it on
// another device.
type SetDeviceLogin struct {
	ID uuid.UUID
	On bool
}

func (c SetDeviceLogin) appID() uuid.UUID { return c.ID }
func (c SetDeviceLogin) apply(a *app.App) error {
	a.SetDeviceLogin(c.On)
	return nil
}

// SetSignIn replaces the ways users may sign in to the app ID by Methods.
type SetSignIn struct {
	ID      uuid.UUID
	Methods []app.Method
}

func (c SetSignIn) appID() uuid.UUID       { return c.ID }
func (c SetSignIn) apply(a *app.App) error { return a.SetSignIn(c.Methods) }

// SetAllowedOrigins replaces the browser origins of the app ID by Origins.
type SetAllowedOrigins struct {
	ID      uuid.UUID
	Origins []string
}

func (c SetAllowedOrigins) appID() uuid.UUID       { return c.ID }
func (c SetAllowedOrigins) apply(a *app.App) error { return a.SetAllowedOrigins(c.Origins) }

// SetEmailLinks sets the pages of the app ID that emails link to.
type SetEmailLinks struct {
	ID    uuid.UUID
	Links EmailLinks
}

func (c SetEmailLinks) appID() uuid.UUID { return c.ID }
func (c SetEmailLinks) apply(a *app.App) error {
	return a.SetEmailLinks(c.Links.VerifyEmail, c.Links.ResetPassword, c.Links.ChangeEmail)
}

// SetLoginPolicy replaces what a sign-in to the app ID does to the user's
// other open sessions by Policy.
type SetLoginPolicy struct {
	ID     uuid.UUID
	Policy session.LoginPolicy
}

func (c SetLoginPolicy) appID() uuid.UUID       { return c.ID }
func (c SetLoginPolicy) apply(a *app.App) error { return a.SetLoginPolicy(c.Policy) }

// SetPasskeys lets the users of the app ID sign in with passkeys of the
// domain RPID from Origins, or turns passkeys off with an empty RPID.
type SetPasskeys struct {
	ID      uuid.UUID
	RPID    string
	Origins []string
}

func (c SetPasskeys) appID() uuid.UUID       { return c.ID }
func (c SetPasskeys) apply(a *app.App) error { return a.SetPasskeys(c.RPID, c.Origins) }

// SetIdentityProvider adds Provider to those the users of the app ID may
// sign in with, or replaces the one of its ID.
type SetIdentityProvider struct {
	ID       uuid.UUID
	Provider app.Provider
}

func (c SetIdentityProvider) appID() uuid.UUID       { return c.ID }
func (c SetIdentityProvider) apply(a *app.App) error { return a.SetProvider(c.Provider) }

// RemoveIdentityProvider takes the provider ProviderID away from the app
// ID.
type RemoveIdentityProvider struct {
	ID         uuid.UUID
	ProviderID string
}

func (c RemoveIdentityProvider) appID() uuid.UUID       { return c.ID }
func (c RemoveIdentityProvider) apply(a *app.App) error { return a.RemoveProvider(c.ProviderID) }

// SetRedirects sets where ward's login page may send the users of the app
// ID back.
type SetRedirects struct {
	ID        uuid.UUID
	Redirects app.Redirects
}

func (c SetRedirects) appID() uuid.UUID       { return c.ID }
func (c SetRedirects) apply(a *app.App) error { return a.SetRedirects(c.Redirects) }

// SetPictureURL sets where the pictures are that the users of the app ID
// have by key.
type SetPictureURL struct {
	ID  uuid.UUID
	URL string
}

func (c SetPictureURL) appID() uuid.UUID       { return c.ID }
func (c SetPictureURL) apply(a *app.App) error { return a.SetPictureURL(c.URL) }

// RenameApp changes the name that the emails of the app ID show to Name.
type RenameApp struct {
	ID   uuid.UUID
	Name string
}

func (c RenameApp) appID() uuid.UUID       { return c.ID }
func (c RenameApp) apply(a *app.App) error { return a.Rename(c.Name) }
