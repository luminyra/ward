package apps

import (
	"context"
	"uuid"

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
// may be made with by Kinds.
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
