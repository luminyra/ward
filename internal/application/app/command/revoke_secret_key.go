package command

import (
	"context"
	"uuid"

	"github.com/luminyra/ward/internal/domain/app"
	"github.com/luminyra/ward/internal/pkg/clock"
)

// RevokeSecretKeyCommand stops one of an app's keys from authenticating.
// Revoking twice is not an error.
type RevokeSecretKeyCommand struct {
	AppID string
	KeyID string
}

type RevokeSecretKeyHandler struct {
	apps  app.Repository
	keys  app.SecretKeyRepository
	clock clock.Clock
}

func NewRevokeSecretKeyHandler(apps app.Repository, keys app.SecretKeyRepository, clock clock.Clock) *RevokeSecretKeyHandler {
	return &RevokeSecretKeyHandler{apps: apps, keys: keys, clock: clock}
}

func (h *RevokeSecretKeyHandler) Handle(ctx context.Context, cmd RevokeSecretKeyCommand) (*app.SecretKey, error) {
	keyID, err := uuid.Parse(cmd.KeyID)
	if err != nil {
		return nil, app.ErrSecretKeyNotFound
	}
	a, err := getApp(ctx, h.apps, cmd.AppID)
	if err != nil {
		return nil, err
	}
	var revoked *app.SecretKey
	err = h.keys.Update(ctx, a.ID(), keyID, func(k *app.SecretKey) error {
		k.Revoke(h.clock.Now())
		revoked = k
		return nil
	})
	if err != nil {
		return nil, err
	}
	return revoked, nil
}
