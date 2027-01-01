package apps

import (
	"context"
	"time"
	"uuid"

	"github.com/luminyra/veto"
	"github.com/luminyra/ward/internal/domain/app"
	"github.com/luminyra/ward/internal/domain/challenge"
	"github.com/luminyra/ward/internal/domain/session"
	"github.com/luminyra/ward/internal/domain/user"
)

// PasswordRules are the rules for new passwords as an operator sets them.
type PasswordRules struct {
	// MinLength is the least number of characters, zero for the default.
	MinLength int
	// BreachCheck refuses passwords known from data breaches. Nil is the
	// default, which does so once ward has an API to ask.
	BreachCheck *bool
}

// SetPasswordPolicy replaces the rules for new passwords in the app ID's pool
// by Policy.
type SetPasswordPolicy struct {
	ID     uuid.UUID
	Policy user.PasswordPolicy
}

func (c SetPasswordPolicy) appID() uuid.UUID       { return c.ID }
func (c SetPasswordPolicy) apply(a *app.App) error { return a.SetPasswordPolicy(c.Policy) }

// SetAccountRates replaces the limits on what acts on an account of the app
// ID's pool by Rates.
type SetAccountRates struct {
	ID    uuid.UUID
	Rates app.AccountRates
}

func (c SetAccountRates) appID() uuid.UUID       { return c.ID }
func (c SetAccountRates) apply(a *app.App) error { return a.SetAccountRates(c.Rates) }

// SetSessionTimes replaces how long the sessions of the app ID last by Times.
type SetSessionTimes struct {
	ID    uuid.UUID
	Times session.Times
}

func (c SetSessionTimes) appID() uuid.UUID       { return c.ID }
func (c SetSessionTimes) apply(a *app.App) error { return a.SetSessionTimes(c.Times) }

// SetCodePolicy replaces how the one-time codes of the app ID work by Policy.
type SetCodePolicy struct {
	ID     uuid.UUID
	Policy challenge.Policy
}

func (c SetCodePolicy) appID() uuid.UUID       { return c.ID }
func (c SetCodePolicy) apply(a *app.App) error { return a.SetCodePolicy(c.Policy) }

// SetDeviceLoginLifetime replaces how long a sign-in to the app ID waits for
// another device by Lifetime.
type SetDeviceLoginLifetime struct {
	ID       uuid.UUID
	Lifetime time.Duration
}

func (c SetDeviceLoginLifetime) appID() uuid.UUID { return c.ID }
func (c SetDeviceLoginLifetime) apply(a *app.App) error {
	return a.SetDeviceLoginLifetime(c.Lifetime)
}

// SetTextRate replaces the limit on the text messages of the app ID by Rate.
type SetTextRate struct {
	ID   uuid.UUID
	Rate app.Rate
}

func (c SetTextRate) appID() uuid.UUID       { return c.ID }
func (c SetTextRate) apply(a *app.App) error { return a.SetTextRate(c.Rate) }

// updateSharers handles a change of what every app of a pool has the same.
type updateSharers[C appChange] struct{ m *Manager }

func (h updateSharers[C]) Handle(ctx context.Context, c C) (*app.App, error) {
	pool, err := h.m.poolOf(ctx, c.appID())
	if err != nil {
		return nil, err
	}
	return h.m.updatePool(ctx, pool, c)
}

// SetPasswordPolicy replaces the rules for new passwords, in every app that
// shares the app's users; zero rules are the defaults. It fails with
// app.ErrNotFound for an unknown app, and reports invalid rules, such as a
// check against breaches that ward has no API for, as a validation error.
func (m *Manager) SetPasswordPolicy(ctx context.Context, id uuid.UUID, r PasswordRules) (*app.App, error) {
	p := user.PasswordPolicy{MinLength: r.MinLength}
	if r.BreachCheck != nil {
		p.AllowBreached = !*r.BreachCheck
		if err := veto.Field("breach_check", *r.BreachCheck, veto.NewRule("NO_BREACH_API",
			"needs passwords.breach_check_url in ward's configuration", func(on bool) bool { return !on || m.Defaults.Breaches })); err != nil {
			return nil, err
		}
	}
	return m.commands().setPasswordPolicy.Handle(ctx, SetPasswordPolicy{ID: id, Policy: p})
}

// SetAccountRates replaces how often the accounts of the app's pool may be
// signed in to and mailed; a zero pair is the deployment's. It fails as
// SetPasswordPolicy does.
func (m *Manager) SetAccountRates(ctx context.Context, id uuid.UUID, r app.AccountRates) (*app.App, error) {
	return m.commands().setAccountRates.Handle(ctx, SetAccountRates{ID: id, Rates: r})
}

// SetSessionTimes replaces how long the app's sessions last; zero times are
// the deployment's. It fails as SetPasswordPolicy does.
func (m *Manager) SetSessionTimes(ctx context.Context, id uuid.UUID, t session.Times) (*app.App, error) {
	if t.Set() {
		if err := veto.Field("idle", t.Idle, veto.NewRule("SHORTER_THAN_ACCESS",
			"must be longer than ward's access tokens last, tokens.access_ttl", func(d time.Duration) bool { return d > m.Defaults.AccessTTL })); err != nil {
			return nil, err
		}
	}
	return m.commands().setSessionTimes.Handle(ctx, SetSessionTimes{ID: id, Times: t})
}

// SetCodePolicy replaces how the app's one-time codes work; zero fields are
// the defaults. It fails as SetPasswordPolicy does.
func (m *Manager) SetCodePolicy(ctx context.Context, id uuid.UUID, p challenge.Policy) (*app.App, error) {
	return m.commands().setCodePolicy.Handle(ctx, SetCodePolicy{ID: id, Policy: p})
}

// SetDeviceLoginLifetime replaces how long a sign-in to the app waits for
// another device; zero is the default. It fails as SetPasswordPolicy does.
func (m *Manager) SetDeviceLoginLifetime(ctx context.Context, id uuid.UUID, d time.Duration) (*app.App, error) {
	return m.commands().setDeviceLoginLifetime.Handle(ctx, SetDeviceLoginLifetime{ID: id, Lifetime: d})
}

// SetTextRate replaces how many texts the app may send; the zero rate is the
// deployment's. It fails as SetPasswordPolicy does.
func (m *Manager) SetTextRate(ctx context.Context, id uuid.UUID, r app.Rate) (*app.App, error) {
	return m.commands().setTextRate.Handle(ctx, SetTextRate{ID: id, Rate: r})
}
