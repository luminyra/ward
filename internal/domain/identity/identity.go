// Package identity links accounts to the OpenID Providers that users sign in
// with, and keeps the sign-ins with them that are under way.
package identity

import (
	"context"
	"errors"
	"time"
	"uuid"
)

// MaxPerUser is how many identities an account may be linked to.
const MaxPerUser = 10

var (
	// ErrNotFound reports that no identity matches.
	ErrNotFound = errors.New("identity: not found")
	// ErrTaken reports that another account of the pool is linked to the
	// provider's subject.
	ErrTaken = errors.New("identity: linked to another account")
	// ErrTooMany reports an account linked to MaxPerUser identities.
	ErrTooMany = errors.New("identity: too many identities")
)

// External is who a provider says signed in.
type External struct {
	// Provider is the provider's ID in the app, Issuer its issuer and
	// Subject its name for the person, which never changes.
	Provider, Issuer, Subject string
	// Email may be empty, or unverified by the provider.
	Email         string
	EmailVerified bool
	// Name is what the person goes by, if the provider says.
	Name string
}

// Identity is a subject of a provider that signs in to an account. No two
// accounts of a pool share one.
type Identity struct {
	ID, UserID, PoolID uuid.UUID
	// Provider, Email: what the identity was linked as, to tell it apart.
	Provider, Issuer, Subject, Email string
	CreatedAt                        time.Time
}

// New links the subject to the account.
func New(userID, poolID uuid.UUID, e External, now time.Time) *Identity {
	return &Identity{
		ID: uuid.NewV7(), UserID: userID, PoolID: poolID, CreatedAt: now,
		Provider: e.Provider, Issuer: e.Issuer, Subject: e.Subject, Email: e.Email,
	}
}

// Repository stores identities.
type Repository interface {
	// Add stores the identity, or returns ErrTaken.
	Add(ctx context.Context, i *Identity) error
	// Find returns the pool's identity of the subject, or ErrNotFound.
	Find(ctx context.Context, poolID uuid.UUID, issuer, subject string) (*Identity, error)
	// OfUser lists the account's identities, oldest first.
	OfUser(ctx context.Context, userID uuid.UUID) ([]*Identity, error)
	// Delete removes the account's identity, or returns ErrNotFound.
	Delete(ctx context.Context, userID, id uuid.UUID) error
	// DeleteAllOfUser removes them all and returns how many there were.
	DeleteAllOfUser(ctx context.Context, userID uuid.UUID) (int64, error)
}
