package factor

import (
	"context"
	"crypto/sha256"
	"errors"
	"time"
	"uuid"

	"github.com/luminyra/ward/internal/domain/session"
)

const (
	// PendingLifetime is how long a sign-in waits for its second factor.
	PendingLifetime = 5 * time.Minute
	// maxTries is how many codes one waiting sign-in takes.
	maxTries = 5
)

// ErrNoPending reports a sign-in that is unknown, done, expired or tried too
// often: the user signs in again.
var ErrNoPending = errors.New("factor: no sign-in waiting")

// Pending is a sign-in whose first factor was right and that waits for the
// second.
type Pending struct {
	id     uuid.UUID
	appID  uuid.UUID
	userID uuid.UUID
	device session.Device
	// password is the digest of the password hash the user had at the first
	// factor, so that a sign-in does not outlive a change of password.
	password  Digest
	tries     int
	expiresAt time.Time
}

// NewPending holds a sign-in of the user to the app from the device.
func NewPending(id, appID, userID uuid.UUID, passwordHash string, device session.Device, now time.Time) *Pending {
	return &Pending{
		id: id, appID: appID, userID: userID, device: device, password: sha256.Sum256([]byte(passwordHash)),
		expiresAt: now.Add(PendingLifetime),
	}
}

// RestorePending rebuilds a stored sign-in. Only repositories call it.
func RestorePending(id, appID, userID uuid.UUID, password Digest, device session.Device, tries int, expiresAt time.Time) *Pending {
	return &Pending{id: id, appID: appID, userID: userID, device: device, password: password, tries: tries, expiresAt: expiresAt}
}

// Check fails with ErrNoPending when the sign-in takes no more codes: it has
// waited too long, no try is left, or the user's password hash is no longer
// the one it began with.
func (p *Pending) Check(now time.Time, passwordHash string) error {
	if !now.Before(p.expiresAt) || p.tries >= maxTries || p.password != sha256.Sum256([]byte(passwordHash)) {
		return ErrNoPending
	}
	return nil
}

// Try spends one of the sign-in's tries, failing as Check does.
func (p *Pending) Try(now time.Time, passwordHash string) error {
	if err := p.Check(now, passwordHash); err != nil {
		return err
	}
	p.tries++
	return nil
}

func (p *Pending) ID() uuid.UUID          { return p.id }
func (p *Pending) AppID() uuid.UUID       { return p.appID }
func (p *Pending) UserID() uuid.UUID      { return p.userID }
func (p *Pending) Device() session.Device { return p.device }
func (p *Pending) Password() Digest       { return p.password }
func (p *Pending) Tries() int             { return p.tries }
func (p *Pending) ExpiresAt() time.Time   { return p.expiresAt }

// PendingRepository stores the sign-ins that wait.
type PendingRepository interface {
	Add(ctx context.Context, p *Pending) error
	// Find returns the app's waiting sign-in, or ErrNoPending.
	Find(ctx context.Context, appID, id uuid.UUID) (*Pending, error)
	// Use applies fn to the app's waiting sign-in. When fn succeeds the
	// sign-in is deleted; when it fails, its tries are kept and fn's error
	// returned. It fails with ErrNoPending for an unknown one. In a
	// transaction, commit it after a failure, so that the try stays counted.
	Use(ctx context.Context, appID, id uuid.UUID, fn func(context.Context, *Pending) error) (*Pending, error)
	// DeleteAllOfUser forgets the user's waiting sign-ins.
	DeleteAllOfUser(ctx context.Context, userID uuid.UUID) error
}
