package app

import (
	"slices"

	"github.com/luminyra/veto"
)

const (
	Open       = "open"
	InviteOnly = "invite_only"
	Closed     = "closed"
)

// Admission applies to all self-registration methods, including providers.
// Existing apps without an explicit policy keep their identifier rules.
func (a *App) Admission() string {
	if a.admission == "" {
		return Open
	}
	return a.admission
}

// TakesSignUps reports whether anyone but the operator could make accounts of
// the app, if its policy admits them.
func (a *App) TakesSignUps() bool {
	return len(a.signUp) != 0 || slices.ContainsFunc(a.providers, Provider.SignsUpWithoutAddress)
}

// SetAdmission sets the policy of the app, and with it that of its pool.
func (a *App) SetAdmission(policy string) error {
	switch policy {
	case Open, InviteOnly, Closed:
		a.admission = policy
		return nil
	default:
		return veto.Field("admission", policy, func(string) error {
			return veto.Fail("ADMISSION", "must be open, invite_only or closed")
		})
	}
}
