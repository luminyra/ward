package session

import (
	"cmp"
	"time"

	"github.com/luminyra/veto"
	"github.com/luminyra/ward/internal/domain/period"
)

// Times are how long an app's sessions last. The zero Times are the
// deployment's.
type Times struct {
	// Idle is how long a session lasts without being refreshed, and Lifetime
	// how long it lasts at most.
	Idle     time.Duration
	Lifetime time.Duration
}

const (
	// LeastTime and MostTime bound both of an app's Times.
	LeastTime = time.Hour
	MostTime  = 365 * 24 * time.Hour
)

// Set reports whether t are an app's own.
func (t Times) Set() bool { return t != Times{} }

// Validate reports every invalid field as a validation error. An app sets both
// times or neither, so that one of them never meets a deployment's other.
func (t Times) Validate() error {
	if !t.Set() {
		return nil
	}
	return veto.All(
		veto.Field("idle", t.Idle, veto.Between(LeastTime, MostTime), period.WholeMinutes),
		veto.Field("lifetime", t.Lifetime, veto.Between(max(t.Idle, LeastTime), max(t.Idle, MostTime)), period.WholeMinutes),
	)
}

// Or returns t, or the deployment's if t is not set.
func (t Times) Or(deployment Times) Times { return cmp.Or(t, deployment) }

// For returns p with the times of an app that sets its own. They hold for the
// sessions that started under longer ones too: see Policy.Shortens.
func (p Policy) For(t Times) Policy {
	if t.Set() {
		p.Idle, p.Lifetime, p.Shortens = t.Idle, t.Lifetime, true
	}
	return p
}
