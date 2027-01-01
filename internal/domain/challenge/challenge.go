// Package challenge holds the one-time codes that show a person receives what
// is sent to an email address or a phone number.
package challenge

import (
	"cmp"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"errors"
	"fmt"
	"math/big"
	"time"
	"uuid"

	"github.com/luminyra/veto"
	"github.com/luminyra/ward/internal/domain/period"
	"github.com/luminyra/ward/internal/domain/user"
)

// Purpose is what entering a code does.
type Purpose string

const (
	// SignIn signs in the account of the destination, or makes one.
	SignIn Purpose = "sign_in"
	// ChangePhone gives a signed-in user the number.
	ChangePhone Purpose = "change_phone"
)

const (
	// Lifetime is how long a code works, and MaxAttempts how many times it may
	// be tried, unless an app's Policy says otherwise. What bounds guessing
	// over many codes is the limit on the entries per destination.
	Lifetime    = 10 * time.Minute
	MaxAttempts = 5

	// The bounds of a Policy.
	LeastLifetime = time.Minute
	MostLifetime  = 30 * time.Minute
	LeastAttempts = 3
	MostAttempts  = 10
)

// Policy is how the codes of an app work. Zero fields are the defaults.
type Policy struct {
	// Lifetime holds for the codes sent from then on, and MaxAttempts for
	// those on their way too.
	Lifetime    time.Duration
	MaxAttempts int
}

// Validate reports every invalid field as a validation error.
func (p Policy) Validate() error {
	p = p.Normalized()
	return veto.All(
		veto.Field("lifetime", p.Lifetime, veto.Between(LeastLifetime, MostLifetime), period.WholeMinutes),
		veto.Field("max_attempts", p.MaxAttempts, veto.Between(LeastAttempts, MostAttempts)),
	)
}

// Normalized returns p with the defaults in place of zero fields.
func (p Policy) Normalized() Policy {
	p.Lifetime = cmp.Or(p.Lifetime, Lifetime)
	p.MaxAttempts = cmp.Or(p.MaxAttempts, MaxAttempts)
	return p
}

// ErrInvalidCode reports a code that is wrong, used, expired or tried too
// often, and a challenge that does not exist.
var ErrInvalidCode = errors.New("challenge: invalid code")

// Challenge is a code awaiting its entry.
type Challenge struct {
	id        uuid.UUID
	appID     uuid.UUID
	userID    uuid.UUID
	purpose   Purpose
	to        user.Identifier
	digest    [sha256.Size]byte
	attempts  int
	expiresAt time.Time
}

// New makes a challenge of the app and returns it with its code, six digits
// that are to be sent to to. userID is the signed-in user who asked, or zero.
func New(id, appID, userID uuid.UUID, purpose Purpose, to user.Identifier, now time.Time, p Policy) (*Challenge, string) {
	// crypto/rand.Int fails only if the system's source does, which crashes
	// the program rather than return.
	n, _ := rand.Int(rand.Reader, big.NewInt(1_000_000))
	code := fmt.Sprintf("%06d", n)
	return &Challenge{
		id: id, appID: appID, userID: userID, purpose: purpose, to: to,
		digest: digest(id, code), expiresAt: now.Add(p.Normalized().Lifetime),
	}, code
}

// digest binds a code to its challenge.
func digest(id uuid.UUID, code string) [sha256.Size]byte {
	return sha256.Sum256(append(id[:], code...))
}

// Restore rebuilds a stored challenge. Only repositories call it.
func Restore(id, appID, userID uuid.UUID, purpose Purpose, to user.Identifier, sum [sha256.Size]byte, attempts int, expiresAt time.Time) *Challenge {
	return &Challenge{id: id, appID: appID, userID: userID, purpose: purpose, to: to, digest: sum, attempts: attempts, expiresAt: expiresAt}
}

// Try spends one attempt on the code. It fails with ErrInvalidCode unless the
// code is right and the challenge still usable.
func (c *Challenge) Try(code string, now time.Time, p Policy) error {
	if !now.Before(c.expiresAt) || c.attempts >= p.Normalized().MaxAttempts {
		return ErrInvalidCode
	}
	c.attempts++
	sum := digest(c.id, code)
	if subtle.ConstantTimeCompare(sum[:], c.digest[:]) != 1 {
		return ErrInvalidCode
	}
	return nil
}

func (c *Challenge) ID() uuid.UUID             { return c.id }
func (c *Challenge) AppID() uuid.UUID          { return c.appID }
func (c *Challenge) UserID() uuid.UUID         { return c.userID }
func (c *Challenge) Purpose() Purpose          { return c.purpose }
func (c *Challenge) To() user.Identifier       { return c.to }
func (c *Challenge) Digest() [sha256.Size]byte { return c.digest }
func (c *Challenge) Attempts() int             { return c.attempts }
func (c *Challenge) ExpiresAt() time.Time      { return c.expiresAt }

// Repository stores challenges.
type Repository interface {
	// Add stores c. Earlier codes keep working, so that nobody can void the
	// one a person is typing by asking for another.
	Add(ctx context.Context, c *Challenge) error
	// Find returns the app's challenge, or ErrInvalidCode.
	Find(ctx context.Context, appID, id uuid.UUID) (*Challenge, error)
	// Use applies fn to the app's challenge. When fn succeeds the challenge
	// is deleted; when it fails, what fn changed is kept and fn's error
	// returned. It fails with ErrInvalidCode for an unknown challenge. Call
	// it outside transactions, so that a failed attempt stays counted.
	Use(ctx context.Context, appID, id uuid.UUID, fn func(*Challenge) error) (*Challenge, error)
}
