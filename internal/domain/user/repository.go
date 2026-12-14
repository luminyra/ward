package user

import (
	"context"
	"uuid"

	"github.com/luminyra/ward/pkg/token"
)

// Repository stores users.
type Repository interface {
	// Add stores a new user, or returns ErrEmailTaken.
	Add(ctx context.Context, u *User) error
	// Get returns the user with the ID, or ErrNotFound.
	Get(ctx context.Context, id uuid.UUID) (*User, error)
	// FindByEmail returns the app's user with the address, compared
	// case-insensitively, or ErrNotFound.
	FindByEmail(ctx context.Context, appID uuid.UUID, email Email) (*User, error)
	// Lock is Get for use inside a transaction: the user cannot change
	// until the transaction ends.
	Lock(ctx context.Context, id uuid.UUID) (*User, error)
	// Update loads the user, applies fn, and saves the result. It returns
	// ErrNotFound for an unknown ID, and ErrEmailTaken when fn moved the
	// user to an address another has.
	Update(ctx context.Context, id uuid.UUID, fn func(u *User) error) error
	// List returns a page of the app's users in the order of their IDs.
	List(ctx context.Context, appID uuid.UUID, page Page) ([]*User, error)
	// Delete removes the user with their sessions and tokens. It returns
	// ErrNotFound for an unknown ID.
	Delete(ctx context.Context, id uuid.UUID) error
}

// Page selects users for Repository.List.
type Page struct {
	// After is the ID of the last user of the previous page, or zero.
	After uuid.UUID
	Limit int
	// Email, unless empty, selects the user with the address, compared
	// case-insensitively.
	Email string
}

// LinkTokenRepository stores one-time tokens.
type LinkTokenRepository interface {
	// Replace stores t and deletes the user's other tokens for the same
	// purpose, so only the latest link works.
	Replace(ctx context.Context, t *LinkToken) error
	// Find returns the token with the digest and purpose without using it
	// up, or returns ErrInvalidLinkToken. The caller checks that it has not
	// expired.
	Find(ctx context.Context, digest token.Digest, purpose Purpose) (*LinkToken, error)
	// Take deletes and returns the token with the digest and purpose, or
	// returns ErrInvalidLinkToken. The caller checks that it has not expired.
	Take(ctx context.Context, digest token.Digest, purpose Purpose) (*LinkToken, error)
	// DeleteAllOfUser deletes the user's tokens of every purpose.
	DeleteAllOfUser(ctx context.Context, userID uuid.UUID) error
}
