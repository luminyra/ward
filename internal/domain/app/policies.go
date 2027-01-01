package app

import (
	"cmp"
	"time"

	"github.com/luminyra/ward/internal/domain/challenge"
	"github.com/luminyra/ward/internal/domain/devicelogin"
	"github.com/luminyra/ward/internal/domain/session"
)

// SetSessionTimes replaces how long the app's sessions last; zero Times are
// the deployment's.
func (a *App) SetSessionTimes(t session.Times) error {
	if err := t.Validate(); err != nil {
		return err
	}
	a.sessionTimes = t
	return nil
}

// SessionTimes are the app's own, or zero.
func (a *App) SessionTimes() session.Times { return a.sessionTimes }

// SetCodePolicy replaces how the app's one-time codes work.
func (a *App) SetCodePolicy(p challenge.Policy) error {
	if err := p.Validate(); err != nil {
		return err
	}
	a.codes = p
	return nil
}

// CodePolicy is how the app's one-time codes work, with the defaults filled in.
func (a *App) CodePolicy() challenge.Policy { return a.codes.Normalized() }

// SetDeviceLoginLifetime replaces how long a sign-in to the app waits for its
// approval on another device; zero is devicelogin.Lifetime.
func (a *App) SetDeviceLoginLifetime(d time.Duration) error {
	if err := devicelogin.ValidateLifetime(d); err != nil {
		return err
	}
	a.deviceLoginLifetime = d
	return nil
}

// DeviceLoginLifetime is how long such a sign-in waits.
func (a *App) DeviceLoginLifetime() time.Duration {
	return cmp.Or(a.deviceLoginLifetime, devicelogin.Lifetime)
}
