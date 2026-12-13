package command

import (
	"context"
	"uuid"

	"github.com/luminyra/ward/internal/domain/app"
	"github.com/luminyra/ward/pkg/clock"
)

// RevokeSecretKeyCommand stops one of an app's keys from authenticating.
// Revoking twice is not an error.
type RevokeSecretKeyCommand struct {
	AppID uuid.UUID
	KeyID uuid.UUID
}

// RevokeSecretKeyHandler runs RevokeSecretKeyCommand.
type RevokeSecretKeyHandler struct {
	apps  app.Repository
	keys  app.SecretKeyRepository
	clock clock.Clock
}

// NewRevokeSecretKeyHandler returns a RevokeSecretKeyHandler.
func NewRevokeSecretKeyHandler(apps app.Repository, keys app.SecretKeyRepository, clock clock.Clock) *RevokeSecretKeyHandler {
	return &RevokeSecretKeyHandler{apps: apps, keys: keys, clock: clock}
}

// Handle fails with app.ErrNotFound for an unknown app, and with
// app.ErrSecretKeyNotFound for a key the app does not have.
func (h *RevokeSecretKeyHandler) Handle(ctx context.Context, cmd RevokeSecretKeyCommand) (*app.SecretKey, error) {
	a, err := h.apps.Get(ctx, cmd.AppID)
	if err != nil {
		return nil, err
	}
	var revoked *app.SecretKey
	err = h.keys.Update(ctx, a.ID(), cmd.KeyID, func(k *app.SecretKey) error {
		k.Revoke(h.clock.Now())
		revoked = k
		return nil
	})
	if err != nil {
		return nil, err
	}
	return revoked, nil
}
