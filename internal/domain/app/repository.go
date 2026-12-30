package app

import (
	"context"
	"uuid"
)

// Repository stores apps.
type Repository interface {
	// Add stores a new app, with a pool of its own when its pool ID is its ID.
	// It fails with ErrNotFound when the pool it joins is gone with its last
	// app. An app that joins a pool takes the pool's admission policy.
	Add(ctx context.Context, a *App) error
	// Get returns ErrNotFound for an unknown ID.
	Get(ctx context.Context, id uuid.UUID) (*App, error)
	// Update loads the app, applies fn, and saves the result in one
	// transaction, the admission policy for every app of the pool. It returns
	// ErrNotFound for an unknown ID.
	Update(ctx context.Context, id uuid.UUID, fn func(a *App) error) error
	// Delete removes the app with its sessions, keys and origins, and its
	// users unless another app shares them, if confirm accepts it, all in
	// one transaction. It returns ErrNotFound for an unknown ID.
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
