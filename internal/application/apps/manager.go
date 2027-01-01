// Package apps holds the use cases for apps: managing them, and the
// lookups that identify callers and check browser origins.
package apps

import (
	"context"
	"errors"
	"sync"
	"uuid"

	"github.com/luminyra/veto"
	"github.com/luminyra/ward/internal/application/usecase"
	"github.com/luminyra/ward/internal/domain/app"
	"github.com/luminyra/ward/internal/domain/session"
	"github.com/luminyra/ward/internal/domain/user"
	"github.com/luminyra/ward/pkg/clock"
	"github.com/luminyra/writ"
)

// Cache holds lookups that a change makes stale.
type Cache interface {
	ForgetApp(id uuid.UUID)
	ForgetOrigins()
	ForgetSecretKey(digest app.Digest)
}

// InviteKeys knows the apps whose invitations ward can check.
type InviteKeys interface {
	Configured(appID uuid.UUID) bool
}

// Manager is what the operator does with apps. After a change it makes the
// Cache forget what the change made stale, whether or not the change
// reported success, as a failed one may still have been applied. All fields
// but Layers are required.
//
// Each change is a writ command (create_app.go, update_app.go, ...), built
// once in usecase.Chain's layers; the methods that change something run
// them. A change is one write of a repository, which runs its own
// transaction, so the commands run in none of their own, and the cache
// forgets after that transaction ends; an icon, and a secret key with its
// event, take several writes, in a transaction of Tx. Reads call the repositories
// directly.
type Manager struct {
	Apps app.Repository
	Keys app.SecretKeyRepository
	// Reads answers the operator, who must see the current state, so it is
	// not cached.
	Reads ReadModel
	Cache Cache
	Clock clock.Clock
	// Console is the ID of the app administrators sign in to, which cannot
	// be deleted.
	Console uuid.UUID
	// Invites says which apps can check invitations.
	Invites   InviteKeys
	Templates app.MailTemplateRepository
	Layouts   Layouts
	// Webhooks keeps the apps' webhooks, and drops what was queued for one
	// it deletes.
	Webhooks app.WebhookRepository
	// IconMaker makes the icons that Icons keeps, and Events what was done to
	// them and to secret keys, each change in a transaction of Tx.
	IconMaker IconMaker
	Icons     app.IconRepository
	Events    app.EventRepository
	Tx        usecase.Transactor
	// Defaults are what holds where apps set nothing.
	Defaults app.Defaults
	// Layers are the outermost layers of every command, such as otelwrit's
	// middleware and writ.Log; nil adds none.
	Layers []writ.Layer

	once sync.Once
	cmd  commands
}

type commands struct {
	ensureConsole          writ.Command[EnsureConsole, *app.App]
	create                 writ.Command[CreateApp, *app.App]
	setSignUp              writ.Command[SetSignUp, *app.App]
	setSignIn              writ.Command[SetSignIn, *app.App]
	setUsernamePolicy      writ.Command[SetUsernamePolicy, *app.App]
	setPasswordPolicy      writ.Command[SetPasswordPolicy, *app.App]
	setAccountRates        writ.Command[SetAccountRates, *app.App]
	setSessionTimes        writ.Command[SetSessionTimes, *app.App]
	setCodePolicy          writ.Command[SetCodePolicy, *app.App]
	setDeviceLoginLifetime writ.Command[SetDeviceLoginLifetime, *app.App]
	setTextRate            writ.Command[SetTextRate, *app.App]
	setDeviceLogin         writ.Command[SetDeviceLogin, *app.App]
	setAllowedOrigins      writ.Command[SetAllowedOrigins, *app.App]
	setEmailLinks          writ.Command[SetEmailLinks, *app.App]
	setLoginPolicy         writ.Command[SetLoginPolicy, *app.App]
	setPasskeys            writ.Command[SetPasskeys, *app.App]
	setProvider            writ.Command[SetIdentityProvider, *app.App]
	removeProvider         writ.Command[RemoveIdentityProvider, *app.App]
	setRedirects           writ.Command[SetRedirects, *app.App]
	setPictureURL          writ.Command[SetPictureURL, *app.App]
	rename                 writ.Command[RenameApp, *app.App]
	delete                 writ.Command[DeleteApp, struct{}]
	createSecretKey        writ.Command[CreateSecretKey, CreatedSecretKey]
	revokeSecretKey        writ.Command[RevokeSecretKey, *app.SecretKey]
	createWebhook          writ.Command[CreateWebhook, *app.Webhook]
	updateWebhook          writ.Command[UpdateWebhook, *app.Webhook]
	rotateWebhookSecret    writ.Command[RotateWebhookSecret, RotatedSecret]
	deleteWebhook          writ.Command[DeleteWebhook, struct{}]
	setIcon                writ.Command[SetIcon, *app.App]
	removeIcon             writ.Command[RemoveIcon, *app.App]
	setMailTemplate        writ.Command[SetMailTemplate, MailTemplate]
	resetMailTemplate      writ.Command[ResetMailTemplate, MailTemplate]
}

// commands builds the commands on first use, once the fields are set.
func (m *Manager) commands() *commands {
	m.once.Do(func() {
		layers := usecase.Chain(m.Layers, nil)
		m.cmd = commands{
			ensureConsole:          writ.NewCommand("apps.EnsureConsole", ensureConsole{m}, layers...),
			create:                 writ.NewCommand("apps.CreateApp", createApp{m}, layers...),
			setSignUp:              writ.NewCommand("apps.SetSignUp", setSignUp{m}, layers...),
			setSignIn:              writ.NewCommand("apps.SetSignIn", updateApp[SetSignIn]{m}, layers...),
			setUsernamePolicy:      writ.NewCommand("apps.SetUsernamePolicy", setUsernamePolicy{m}, layers...),
			setPasswordPolicy:      writ.NewCommand("apps.SetPasswordPolicy", updateSharers[SetPasswordPolicy]{m}, layers...),
			setAccountRates:        writ.NewCommand("apps.SetAccountRates", updateSharers[SetAccountRates]{m}, layers...),
			setSessionTimes:        writ.NewCommand("apps.SetSessionTimes", updateApp[SetSessionTimes]{m}, layers...),
			setCodePolicy:          writ.NewCommand("apps.SetCodePolicy", updateApp[SetCodePolicy]{m}, layers...),
			setDeviceLoginLifetime: writ.NewCommand("apps.SetDeviceLoginLifetime", updateApp[SetDeviceLoginLifetime]{m}, layers...),
			setTextRate:            writ.NewCommand("apps.SetTextRate", updateApp[SetTextRate]{m}, layers...),
			setDeviceLogin:         writ.NewCommand("apps.SetDeviceLogin", updateApp[SetDeviceLogin]{m}, layers...),
			setAllowedOrigins:      writ.NewCommand("apps.SetAllowedOrigins", updateApp[SetAllowedOrigins]{m}, layers...),
			setEmailLinks:          writ.NewCommand("apps.SetEmailLinks", updateApp[SetEmailLinks]{m}, layers...),
			setLoginPolicy:         writ.NewCommand("apps.SetLoginPolicy", updateApp[SetLoginPolicy]{m}, layers...),
			setPasskeys:            writ.NewCommand("apps.SetPasskeys", updateApp[SetPasskeys]{m}, layers...),
			setProvider:            writ.NewCommand("apps.SetIdentityProvider", updateApp[SetIdentityProvider]{m}, layers...),
			removeProvider:         writ.NewCommand("apps.RemoveIdentityProvider", updateApp[RemoveIdentityProvider]{m}, layers...),
			setRedirects:           writ.NewCommand("apps.SetRedirects", updateApp[SetRedirects]{m}, layers...),
			setPictureURL:          writ.NewCommand("apps.SetPictureURL", updateApp[SetPictureURL]{m}, layers...),
			rename:                 writ.NewCommand("apps.RenameApp", updateApp[RenameApp]{m}, layers...),
			delete:                 writ.NewCommand("apps.DeleteApp", deleteApp{m}, layers...),
			createSecretKey:        writ.NewCommand("apps.CreateSecretKey", createSecretKey{m}, layers...),
			revokeSecretKey:        writ.NewCommand("apps.RevokeSecretKey", revokeSecretKey{m}, layers...),
			createWebhook:          writ.NewCommand("apps.CreateWebhook", createWebhook{m}, layers...),
			updateWebhook:          writ.NewCommand("apps.UpdateWebhook", updateWebhook{m}, layers...),
			rotateWebhookSecret:    writ.NewCommand("apps.RotateWebhookSecret", rotateWebhookSecret{m}, layers...),
			deleteWebhook:          writ.NewCommand("apps.DeleteWebhook", deleteWebhook{m}, layers...),
			setIcon:                writ.NewCommand("apps.SetIcon", setIcon{m}, layers...),
			removeIcon:             writ.NewCommand("apps.RemoveIcon", removeIcon{m}, layers...),
			setMailTemplate:        writ.NewCommand("apps.SetMailTemplate", setMailTemplate{m}, layers...),
			resetMailTemplate:      writ.NewCommand("apps.ResetMailTemplate", resetMailTemplate{m}, layers...),
		}
	})
	return &m.cmd
}

// NewApp is an app to add.
type NewApp struct {
	Name string
	// ShareUsersWith is the ID of an app whose pool of users the new one
	// joins, taking its admission and username policies, or empty for a pool of its own.
	ShareUsersWith string
	// CloseSignUp disables the default email sign-up before insertion.
	CloseSignUp bool
}

// Create adds an app with no allowed origins and no keys. It reports an
// invalid name, and an app to share users with that there is not, as a
// validation error.
func (m *Manager) Create(ctx context.Context, n NewApp) (*app.App, error) {
	return m.commands().create.Handle(ctx, CreateApp{App: n})
}

// pool returns the pool of the app that a request to share users names.
func (m *Manager) pool(ctx context.Context, appID string) (uuid.UUID, error) {
	id, err := app.ParseID(appID)
	var other *app.App
	if err == nil {
		other, err = m.Apps.Get(ctx, id)
	}
	if errors.Is(err, app.ErrNotFound) {
		return uuid.UUID{}, noAppToShare(appID)
	}
	if err != nil {
		return uuid.UUID{}, err
	}
	return other.PoolID(), nil
}

func noAppToShare(appID string) error {
	return veto.Field("share_users_with", appID, veto.NewRule("UNKNOWN_APP_ID", "must be the ID of an app",
		func(string) bool { return false }))
}

// SetSignUp replaces the kinds of identifier a new account may be made with in
// the app. It fails with app.ErrNotFound for an unknown app, and reports
// kinds ward does not sign up with as a validation error. A policy, unless
// empty, becomes that of every app that shares the app's users; invite_only is
// refused with a validation error while one of them that takes sign-ups has no
// invitation key.
func (m *Manager) SetSignUp(ctx context.Context, id uuid.UUID, kinds []user.Kind, admission string) (*app.App, error) {
	return m.commands().setSignUp.Handle(ctx, SetSignUp{ID: id, Kinds: kinds, Admission: admission})
}

// SetSignIn replaces the ways users may sign in to the app. It fails with
// app.ErrNotFound for an unknown app, and reports unknown methods as a
// validation error.
func (m *Manager) SetSignIn(ctx context.Context, id uuid.UUID, methods []app.Method) (*app.App, error) {
	return m.commands().setSignIn.Handle(ctx, SetSignIn{ID: id, Methods: methods})
}

// SetUsernamePolicy replaces how users may choose usernames, in every app that
// shares the app's users; the zero policy limits nothing. It fails with
// app.ErrNotFound for an unknown app, and reports an invalid policy as a
// validation error.
func (m *Manager) SetUsernamePolicy(ctx context.Context, id uuid.UUID, p user.UsernamePolicy) (*app.App, error) {
	return m.commands().setUsernamePolicy.Handle(ctx, SetUsernamePolicy{ID: id, Policy: p})
}

// SetDeviceLogin says whether users may sign in to the app by approving it on
// another device. It fails with app.ErrNotFound for an unknown app.
func (m *Manager) SetDeviceLogin(ctx context.Context, id uuid.UUID, on bool) (*app.App, error) {
	return m.commands().setDeviceLogin.Handle(ctx, SetDeviceLogin{ID: id, On: on})
}

// Get fails with app.ErrNotFound for an unknown app.
func (m *Manager) Get(ctx context.Context, id uuid.UUID) (*app.App, error) {
	return m.Reads.AppByID(ctx, id)
}

// List returns every app, oldest first. An instance serves a handful of
// apps, so the list is not paginated.
func (m *Manager) List(ctx context.Context) ([]*app.App, error) {
	return m.Reads.AllApps(ctx)
}

// SetAllowedOrigins replaces the browser origins of an app. It fails with
// app.ErrNotFound for an unknown app, and reports invalid origins as a
// validation error.
func (m *Manager) SetAllowedOrigins(ctx context.Context, id uuid.UUID, origins []string) (*app.App, error) {
	return m.commands().setAllowedOrigins.Handle(ctx, SetAllowedOrigins{ID: id, Origins: origins})
}

// SetEmailLinks sets the app pages that emails link to; empty ones are
// unset. It fails with app.ErrNotFound for an unknown app, and reports
// invalid links as a validation error.
func (m *Manager) SetEmailLinks(ctx context.Context, id uuid.UUID, links EmailLinks) (*app.App, error) {
	return m.commands().setEmailLinks.Handle(ctx, SetEmailLinks{ID: id, Links: links})
}

// EmailLinks are the page URLs as the operator gives them.
type EmailLinks struct {
	VerifyEmail   string
	ResetPassword string
	ChangeEmail   string
}

// SetLoginPolicy replaces what a sign-in does to the user's other open
// sessions. It fails with app.ErrNotFound for an unknown app, and reports an
// invalid policy as a validation error.
func (m *Manager) SetLoginPolicy(ctx context.Context, id uuid.UUID, p session.LoginPolicy) (*app.App, error) {
	return m.commands().setLoginPolicy.Handle(ctx, SetLoginPolicy{ID: id, Policy: p})
}

// SetPasskeys lets users sign in with passkeys of the domain from the
// origins, or turns passkeys off with an empty rpID; see app.App.SetPasskeys.
// It fails with app.ErrNotFound for an unknown app.
func (m *Manager) SetPasskeys(ctx context.Context, id uuid.UUID, rpID string, origins []string) (*app.App, error) {
	return m.commands().setPasskeys.Handle(ctx, SetPasskeys{ID: id, RPID: rpID, Origins: origins})
}

// SetIdentityProvider adds a provider that the app's users may sign in with,
// or replaces the one of its ID; see app.App.SetProvider.
func (m *Manager) SetIdentityProvider(ctx context.Context, id uuid.UUID, p app.Provider) (*app.App, error) {
	return m.commands().setProvider.Handle(ctx, SetIdentityProvider{ID: id, Provider: p})
}

// RemoveIdentityProvider takes a provider away. It fails with
// app.ErrUnknownProvider.
func (m *Manager) RemoveIdentityProvider(ctx context.Context, id uuid.UUID, providerID string) (*app.App, error) {
	return m.commands().removeProvider.Handle(ctx, RemoveIdentityProvider{ID: id, ProviderID: providerID})
}

// SetRedirects sets where ward's login page may send the app's users back; see
// app.App.SetRedirects. It fails with app.ErrNotFound for an unknown app.
func (m *Manager) SetRedirects(ctx context.Context, id uuid.UUID, r app.Redirects) (*app.App, error) {
	return m.commands().setRedirects.Handle(ctx, SetRedirects{ID: id, Redirects: r})
}

// SetPictureURL sets where the pictures are that the app's users have by key,
// or clears it with an empty url; see app.App.SetPictureURL. It fails with
// app.ErrNotFound for an unknown app.
func (m *Manager) SetPictureURL(ctx context.Context, id uuid.UUID, url string) (*app.App, error) {
	return m.commands().setPictureURL.Handle(ctx, SetPictureURL{ID: id, URL: url})
}

// Rename changes the name that the app's emails show. It fails with
// app.ErrNotFound for an unknown app.
func (m *Manager) Rename(ctx context.Context, id uuid.UUID, name string) (*app.App, error) {
	return m.commands().rename.Handle(ctx, RenameApp{ID: id, Name: name})
}

// Delete removes the app with its sessions and keys, and its users unless
// another app shares them, for good.
// confirmName must be the app's name. It fails with app.ErrNotFound for an
// unknown app.
func (m *Manager) Delete(ctx context.Context, id uuid.UUID, confirmName string) error {
	_, err := m.commands().delete.Handle(ctx, DeleteApp{ID: id, ConfirmName: confirmName})
	return err
}

func (m *Manager) update(ctx context.Context, id uuid.UUID, change func(*app.App) error) (*app.App, error) {
	defer m.Cache.ForgetApp(id)
	var updated *app.App
	err := m.Apps.Update(ctx, id, func(a *app.App) error {
		updated = a
		return change(a)
	})
	if err != nil {
		return nil, err
	}
	return updated, nil
}

// CreatedSecretKey carries the only copy of the secret. Ward keeps its
// digest.
type CreatedSecretKey struct {
	Key    *app.SecretKey
	Secret string
}

// CreateSecretKey issues a backend credential for an app. It fails with
// app.ErrNotFound for an unknown app. The cache has nothing to forget: no
// one could have looked up the new key before.
func (m *Manager) CreateSecretKey(ctx context.Context, appID uuid.UUID, readOnly bool, by uuid.UUID) (CreatedSecretKey, error) {
	return m.commands().createSecretKey.Handle(ctx, CreateSecretKey{AppID: appID, ReadOnly: readOnly, By: by})
}

// ListSecretKeys lists an app's keys, revoked ones included. It fails with
// app.ErrNotFound for an unknown app.
func (m *Manager) ListSecretKeys(ctx context.Context, appID uuid.UUID) ([]*app.SecretKey, error) {
	a, err := m.Reads.AppByID(ctx, appID)
	if err != nil {
		return nil, err
	}
	return m.Reads.SecretKeysOfApp(ctx, a.ID())
}

// RevokeSecretKey stops one of an app's keys from authenticating. Revoking
// twice is not an error. It fails with app.ErrNotFound for an unknown app,
// and with app.ErrSecretKeyNotFound for a key the app does not have.
func (m *Manager) RevokeSecretKey(ctx context.Context, appID, keyID, by uuid.UUID) (*app.SecretKey, error) {
	return m.commands().revokeSecretKey.Handle(ctx, RevokeSecretKey{AppID: appID, KeyID: keyID, By: by})
}

// CreateWebhook subscribes an endpoint to the app's events, sent nothing
// unless enabled. Its secret is Secret of the webhook returned. It fails with app.ErrNotFound for an
// unknown app and app.ErrTooManyWebhooks past app.MaxWebhooks, and reports
// an invalid spec as a validation error.
func (m *Manager) CreateWebhook(ctx context.Context, appID uuid.UUID, spec app.WebhookSpec, enabled bool) (*app.Webhook, error) {
	return m.commands().createWebhook.Handle(ctx, CreateWebhook{AppID: appID, Spec: spec, Enabled: enabled})
}

// ListWebhooks lists the app's webhooks, oldest first. It fails with
// app.ErrNotFound for an unknown app.
func (m *Manager) ListWebhooks(ctx context.Context, appID uuid.UUID) ([]*app.Webhook, error) {
	if _, err := m.Reads.AppByID(ctx, appID); err != nil {
		return nil, err
	}
	return m.Webhooks.List(ctx, appID)
}

// GetWebhook returns one of the app's webhooks, or app.ErrWebhookNotFound.
func (m *Manager) GetWebhook(ctx context.Context, appID, id uuid.UUID) (*app.Webhook, error) {
	return m.Webhooks.Get(ctx, appID, id)
}

// WebhookChange is what UpdateWebhook changes: the fields that are not nil.
type WebhookChange struct {
	URL         *string
	EventTypes  *[]string
	Description *string
	Enabled     *bool
}

// UpdateWebhook applies change to one of the app's webhooks. It fails with
// app.ErrWebhookNotFound, and reports an invalid change as a validation
// error.
func (m *Manager) UpdateWebhook(ctx context.Context, appID, id uuid.UUID, change WebhookChange) (*app.Webhook, error) {
	return m.commands().updateWebhook.Handle(ctx, UpdateWebhook{AppID: appID, ID: id, Change: change})
}

// RotateWebhookSecret gives one of the app's webhooks a new secret, which it
// returns; the old one still signs for app.RotationOverlap. It fails with
// app.ErrWebhookNotFound.
func (m *Manager) RotateWebhookSecret(ctx context.Context, appID, id uuid.UUID) (*app.Webhook, string, error) {
	rotated, err := m.commands().rotateWebhookSecret.Handle(ctx, RotateWebhookSecret{AppID: appID, ID: id})
	return rotated.Webhook, rotated.Secret, err
}

// DeleteWebhook removes one of the app's webhooks. It fails with
// app.ErrWebhookNotFound.
func (m *Manager) DeleteWebhook(ctx context.Context, appID, id uuid.UUID) error {
	_, err := m.commands().deleteWebhook.Handle(ctx, DeleteWebhook{AppID: appID, ID: id})
	return err
}
