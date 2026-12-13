package command

import (
	"context"
	"uuid"

	"github.com/luminyra/ward/internal/domain/app"
	"github.com/luminyra/ward/pkg/clock"
)

// CreateSecretKeyCommand issues a backend credential for an app.
type CreateSecretKeyCommand struct {
	AppID uuid.UUID
}

// CreatedSecretKey carries the only copy of the secret. Ward keeps its
// digest.
type CreatedSecretKey struct {
	Key    *app.SecretKey
	Secret string
}

// CreateSecretKeyHandler runs CreateSecretKeyCommand.
type CreateSecretKeyHandler struct {
	apps  app.Repository
	keys  app.SecretKeyRepository
	clock clock.Clock
}

// NewCreateSecretKeyHandler returns a CreateSecretKeyHandler.
func NewCreateSecretKeyHandler(apps app.Repository, keys app.SecretKeyRepository, clock clock.Clock) *CreateSecretKeyHandler {
	return &CreateSecretKeyHandler{apps: apps, keys: keys, clock: clock}
}

// Handle fails with app.ErrNotFound for an unknown app.
func (h *CreateSecretKeyHandler) Handle(ctx context.Context, cmd CreateSecretKeyCommand) (CreatedSecretKey, error) {
	a, err := h.apps.Get(ctx, cmd.AppID)
	if err != nil {
		return CreatedSecretKey{}, err
	}
	secret := app.GenerateSecretKey()
	k, err := app.NewSecretKey(uuid.NewV7(), a.ID(), secret, h.clock.Now())
	if err != nil {
		return CreatedSecretKey{}, err
	}
	if err := h.keys.Add(ctx, k); err != nil {
		return CreatedSecretKey{}, err
	}
	return CreatedSecretKey{Key: k, Secret: secret}, nil
}
