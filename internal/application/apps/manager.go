// Package apps holds the use cases for apps: managing them, and the
// lookups that identify callers and check browser origins.
package apps

import (
	"context"
	"errors"
	"uuid"

	"github.com/luminyra/veto"
	"github.com/luminyra/ward/internal/domain/app"
	"github.com/luminyra/ward/internal/domain/session"
	"github.com/luminyra/ward/internal/domain/user"
	"github.com/luminyra/ward/pkg/clock"
)

// Cache holds lookups that a change makes stale.
type Cache interface {
	ForgetApp(id uuid.UUID)
	ForgetOrigins()
	ForgetSecretKey(digest app.Digest)
}

// Manager is what the operator does with apps. After a change it makes the
// Cache forget what the change made stale, whether or not the change
// reported success, as a failed one may still have been applied. All fields
// are required.
type Manager struct {
	Apps app.Repository
	Keys app.SecretKeyRepository
	// Reads answers the operator, who must see the current state, so it is
	// not cached.
	Reads     ReadModel
	Cache     Cache
	Clock     clock.Clock
	Templates app.MailTemplateRepository
	Layouts   Layouts
	// Webhooks keeps the apps' webhooks, and drops what was queued for one
	// it deletes.
	Webhooks app.WebhookRepository
}

// NewApp is an app to add.
type NewApp struct {
	Name string
	// ShareUsersWith is the ID of an app whose pool of users the new one
	// joins, or empty for a pool of its own.
	ShareUsersWith string
}

// Create adds an app with no allowed origins and no keys. It reports an
// invalid name, and an app to share users with that there is not, as a
// validation error.
func (m *Manager) Create(ctx context.Context, n NewApp) (*app.App, error) {
	a, err := app.New(uuid.NewV7(), n.Name, m.Clock.Now())
	if err != nil {
		return nil, err
	}
	if n.ShareUsersWith != "" {
		other, err := m.pool(ctx, n.ShareUsersWith)
		if err != nil {
			return nil, err
		}
		a.JoinPool(other)
	}
	defer m.Cache.ForgetApp(a.ID())
	if err := m.Apps.Add(ctx, a); err != nil {
		// The pool can go between the look above and the adding.
		if n.ShareUsersWith != "" && errors.Is(err, app.ErrNotFound) {
			return nil, noAppToShare(n.ShareUsersWith)
		}
		return nil, err
	}
	return a, nil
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
// kinds ward does not sign up with as a validation error.
func (m *Manager) SetSignUp(ctx context.Context, id uuid.UUID, kinds []user.Kind) (*app.App, error) {
	return m.update(ctx, id, func(a *app.App) error { return a.SetSignUp(kinds) })
}

// SetSignIn replaces the ways users may sign in to the app. It fails with
// app.ErrNotFound for an unknown app, and reports unknown methods as a
// validation error.
func (m *Manager) SetSignIn(ctx context.Context, id uuid.UUID, methods []app.Method) (*app.App, error) {
	return m.update(ctx, id, func(a *app.App) error { return a.SetSignIn(methods) })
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
	defer m.Cache.ForgetOrigins()
	return m.update(ctx, id, func(a *app.App) error { return a.SetAllowedOrigins(origins) })
}

// SetEmailLinks sets the app pages that emails link to; empty ones are
// unset. It fails with app.ErrNotFound for an unknown app, and reports
// invalid links as a validation error.
func (m *Manager) SetEmailLinks(ctx context.Context, id uuid.UUID, links EmailLinks) (*app.App, error) {
	return m.update(ctx, id, func(a *app.App) error {
		return a.SetEmailLinks(links.VerifyEmail, links.ResetPassword, links.ChangeEmail)
	})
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
	return m.update(ctx, id, func(a *app.App) error { return a.SetLoginPolicy(p) })
}

// SetPasskeys lets users sign in with passkeys of the domain from the
// origins, or turns passkeys off with an empty rpID; see app.App.SetPasskeys.
// It fails with app.ErrNotFound for an unknown app.
func (m *Manager) SetPasskeys(ctx context.Context, id uuid.UUID, rpID string, origins []string) (*app.App, error) {
	return m.update(ctx, id, func(a *app.App) error { return a.SetPasskeys(rpID, origins) })
}

// SetIdentityProvider adds a provider that the app's users may sign in with,
// or replaces the one of its ID; see app.App.SetProvider.
func (m *Manager) SetIdentityProvider(ctx context.Context, id uuid.UUID, p app.Provider) (*app.App, error) {
	return m.update(ctx, id, func(a *app.App) error { return a.SetProvider(p) })
}

// RemoveIdentityProvider takes a provider away. It fails with
// app.ErrUnknownProvider.
func (m *Manager) RemoveIdentityProvider(ctx context.Context, id uuid.UUID, providerID string) (*app.App, error) {
	return m.update(ctx, id, func(a *app.App) error { return a.RemoveProvider(providerID) })
}

// SetRedirects sets where ward's login page may send the app's users back; see
// app.App.SetRedirects. It fails with app.ErrNotFound for an unknown app.
func (m *Manager) SetRedirects(ctx context.Context, id uuid.UUID, r app.Redirects) (*app.App, error) {
	return m.update(ctx, id, func(a *app.App) error { return a.SetRedirects(r) })
}

// Rename changes the name that the app's emails show. It fails with
// app.ErrNotFound for an unknown app.
func (m *Manager) Rename(ctx context.Context, id uuid.UUID, name string) (*app.App, error) {
	return m.update(ctx, id, func(a *app.App) error { return a.Rename(name) })
}

// Delete removes the app with its sessions and keys, and its users unless
// another app shares them, for good.
// confirmName must be the app's name. It fails with app.ErrNotFound for an
// unknown app.
func (m *Manager) Delete(ctx context.Context, id uuid.UUID, confirmName string) error {
	keys, err := m.Reads.SecretKeysOfApp(ctx, id)
	if err != nil {
		return err
	}
	defer func() {
		m.Cache.ForgetApp(id)
		m.Cache.ForgetOrigins()
		for _, k := range keys {
			m.Cache.ForgetSecretKey(k.Digest())
		}
	}()
	return m.Apps.Delete(ctx, id, func(a *app.App) error {
		return veto.Field("confirm_name", confirmName, veto.NewRule("NAME_MISMATCH", "must be the name of the app",
			func(name string) bool { return name == a.Name() }))
	})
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
func (m *Manager) CreateSecretKey(ctx context.Context, appID uuid.UUID) (CreatedSecretKey, error) {
	a, err := m.Apps.Get(ctx, appID)
	if err != nil {
		return CreatedSecretKey{}, err
	}
	secret := app.GenerateSecretKey()
	k, err := app.NewSecretKey(uuid.NewV7(), a.ID(), secret, m.Clock.Now())
	if err != nil {
		return CreatedSecretKey{}, err
	}
	if err := m.Keys.Add(ctx, k); err != nil {
		return CreatedSecretKey{}, err
	}
	return CreatedSecretKey{Key: k, Secret: secret}, nil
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
func (m *Manager) RevokeSecretKey(ctx context.Context, appID, keyID uuid.UUID) (*app.SecretKey, error) {
	a, err := m.Apps.Get(ctx, appID)
	if err != nil {
		return nil, err
	}
	var revoked *app.SecretKey
	defer func() {
		if revoked != nil {
			m.Cache.ForgetSecretKey(revoked.Digest())
		}
	}()
	err = m.Keys.Update(ctx, a.ID(), keyID, func(k *app.SecretKey) error {
		k.Revoke(m.Clock.Now())
		revoked = k
		return nil
	})
	if err != nil {
		return nil, err
	}
	return revoked, nil
}

// CreateWebhook subscribes an endpoint to the app's events. Its secret is
// Secret of the webhook returned. It fails with app.ErrNotFound for an
// unknown app and app.ErrTooManyWebhooks past app.MaxWebhooks, and reports
// an invalid spec as a validation error.
func (m *Manager) CreateWebhook(ctx context.Context, appID uuid.UUID, spec app.WebhookSpec) (*app.Webhook, error) {
	w, err := app.NewWebhook(uuid.NewV7(), appID, spec, m.Clock.Now())
	if err != nil {
		return nil, err
	}
	if err := m.Webhooks.Add(ctx, w); err != nil {
		return nil, err
	}
	return w, nil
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
	Disabled    *bool
}

// UpdateWebhook applies change to one of the app's webhooks. It fails with
// app.ErrWebhookNotFound, and reports an invalid change as a validation
// error.
func (m *Manager) UpdateWebhook(ctx context.Context, appID, id uuid.UUID, change WebhookChange) (*app.Webhook, error) {
	var updated *app.Webhook
	err := m.Webhooks.Update(ctx, appID, id, func(w *app.Webhook) error {
		now, spec := m.Clock.Now(), w.Spec()
		if change.URL != nil {
			spec.URL = *change.URL
		}
		if change.EventTypes != nil {
			spec.EventTypes = *change.EventTypes
		}
		if change.Description != nil {
			spec.Description = *change.Description
		}
		if change.URL != nil || change.EventTypes != nil || change.Description != nil {
			if err := w.Update(spec, now); err != nil {
				return err
			}
		}
		if change.Disabled != nil {
			w.SetDisabled(*change.Disabled, now)
		}
		updated = w
		return nil
	})
	if err != nil {
		return nil, err
	}
	return updated, nil
}

// RotateWebhookSecret gives one of the app's webhooks a new secret, which it
// returns; the old one still signs for app.RotationOverlap. It fails with
// app.ErrWebhookNotFound.
func (m *Manager) RotateWebhookSecret(ctx context.Context, appID, id uuid.UUID) (*app.Webhook, string, error) {
	var rotated *app.Webhook
	var secret string
	err := m.Webhooks.Update(ctx, appID, id, func(w *app.Webhook) error {
		secret, rotated = w.RotateSecret(m.Clock.Now()), w
		return nil
	})
	if err != nil {
		return nil, "", err
	}
	return rotated, secret, nil
}

// DeleteWebhook removes one of the app's webhooks. It fails with
// app.ErrWebhookNotFound.
func (m *Manager) DeleteWebhook(ctx context.Context, appID, id uuid.UUID) error {
	return m.Webhooks.Delete(ctx, appID, id)
}
