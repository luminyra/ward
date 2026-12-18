package machine

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"strings"
	"time"
	"uuid"

	"github.com/luminyra/ward/internal/domain/activity"
)

// EnrollmentPrefix starts every enrollment code.
const EnrollmentPrefix = "enroll_"

// EnrollmentCode is a one-time code with which a machine registers a key of
// its own. Ward keeps only its digest.
type EnrollmentCode struct {
	Code      string
	ExpiresAt time.Time
}

// NewEnrollmentCode makes a code of 32 random bytes that lasts ttl.
func NewEnrollmentCode(now time.Time, ttl time.Duration) EnrollmentCode {
	var b [32]byte
	_, _ = rand.Read(b[:])
	return EnrollmentCode{Code: EnrollmentPrefix + base64.RawURLEncoding.EncodeToString(b[:]), ExpiresAt: now.Add(ttl)}
}

// EnrollmentDigest returns the digest that a code is kept as, or false for
// what cannot be one.
func EnrollmentDigest(code string) ([sha256.Size]byte, bool) {
	rest, ok := strings.CutPrefix(code, EnrollmentPrefix)
	if !ok || len(rest) != 43 {
		return [sha256.Size]byte{}, false
	}
	return sha256.Sum256([]byte(code)), true
}

// EventKind says what happened to a machine.
type EventKind string

const (
	Created  EventKind = "created"
	Updated  EventKind = "updated"
	Enrolled EventKind = "enrolled"
	// KeyAdded and KeyRemoved are of the keys it signs with.
	KeyAdded   EventKind = "key_added"
	KeyRemoved EventKind = "key_removed"
	Disabled   EventKind = "disabled"
	Enabled    EventKind = "enabled"
	// TokenRejected: an assertion that named the machine was refused.
	TokenRejected EventKind = "token_rejected"
)

// Event is one thing that happened to a machine. It goes when the machine
// does.
type Event struct {
	ID        uuid.UUID
	MachineID uuid.UUID
	Kind      EventKind
	At        time.Time
	Client    activity.Client
}

// NewEvent records that kind happened to the machine in the request of ctx.
func NewEvent(ctx context.Context, machineID uuid.UUID, kind EventKind, at time.Time) *Event {
	return &Event{ID: uuid.NewV7(), MachineID: machineID, Kind: kind, At: at, Client: activity.ClientFrom(ctx)}
}

// Repository keeps machines, their keys, their enrollment codes, the
// assertions they used and their events. A machine whose app or owner is
// deleted goes with them.
type Repository interface {
	Add(ctx context.Context, m *Machine) error
	// Get returns the machine with its keys, or fails with ErrNotFound.
	Get(ctx context.Context, id uuid.UUID) (*Machine, error)
	// Update locks the machine, gives it to fn and saves its name, grants and
	// state if fn succeeds. It fails with ErrNotFound.
	Update(ctx context.Context, id uuid.UUID, fn func(*Machine) error) error
	// Delete removes the machine with its keys and events.
	Delete(ctx context.Context, id uuid.UUID) error
	// List returns up to limit machines of the app, of the owner unless it
	// is zero, oldest first, after the one with the ID.
	List(ctx context.Context, appID, ownerID, after uuid.UUID, limit int) ([]*Machine, error)
	// OwnedBy returns the IDs of every machine the user owns, of any app.
	OwnedBy(ctx context.Context, userID uuid.UUID) ([]uuid.UUID, error)

	// AddKey fails with ErrKeyExists for a key the machine has.
	AddKey(ctx context.Context, machineID uuid.UUID, k *Key) error
	// DeleteKey fails with ErrKeyNotFound.
	DeleteKey(ctx context.Context, machineID uuid.UUID, keyID string) error
	// KeyUsed records that the key got a token at.
	KeyUsed(ctx context.Context, machineID uuid.UUID, keyID string, at time.Time) error

	// SetEnrollment keeps the digest of the machine's enrollment code, in
	// place of any earlier one.
	SetEnrollment(ctx context.Context, machineID uuid.UUID, digest [sha256.Size]byte, expiresAt time.Time) error
	// TakeEnrollment removes the code of the digest and returns its machine,
	// or fails with ErrInvalidEnrollment for one unknown or expired at now.
	TakeEnrollment(ctx context.Context, digest [sha256.Size]byte, now time.Time) (uuid.UUID, error)
	// UseAssertion records the ID of an assertion until it expires, or fails
	// with ErrReplayed for one used before.
	UseAssertion(ctx context.Context, machineID uuid.UUID, id string, expiresAt time.Time) error
	// DeleteExpired forgets the enrollment codes and assertion IDs that
	// expired before now.
	DeleteExpired(ctx context.Context, now time.Time) (int64, error)

	AddEvent(ctx context.Context, e *Event) error
	// Events returns up to limit of the machine's events, newest first,
	// before the one with the ID, or from the newest for the zero ID.
	Events(ctx context.Context, machineID, before uuid.UUID, limit int) ([]*Event, error)
	// DeleteEventsBefore forgets the events older than t.
	DeleteEventsBefore(ctx context.Context, t time.Time) (int64, error)
}
