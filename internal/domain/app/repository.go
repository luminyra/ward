package app

import (
	"context"
	"uuid"
)

// Repository stores apps.
type Repository interface {
	Add(ctx context.Context, a *App) error
	// Get returns ErrNotFound for an unknown ID.
	Get(ctx context.Context, id uuid.UUID) (*App, error)
	// Update loads the app, applies fn, and saves the result in one
	// transaction. It returns ErrNotFound for an unknown ID.
	Update(ctx context.Context, id uuid.UUID, fn func(a *App) error) error
	// Delete removes the app with its users, sessions, keys and origins, if
	// confirm accepts it, all in one transaction. It returns ErrNotFound
	// for an unknown ID.
	Delete(ctx context.Context, id uuid.UUID, confirm func(a *App) error) error
}

// SecretKeyRepository stores secret keys.
type SecretKeyRepository interface {
	Add(ctx context.Context, k *SecretKey) error
	// Update loads the app's key, applies fn, and saves the result in one
	// transaction. It returns ErrSecretKeyNotFound when the app has no key
	// with that ID.
	Update(ctx context.Context, appID, keyID uuid.UUID, fn func(k *SecretKey) error) error
}
