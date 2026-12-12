package command

import (
	"context"
	"uuid"

	"github.com/luminyra/ward/internal/domain/app"
	"github.com/luminyra/ward/internal/pkg/clock"
)

// CreateSecretKeyCommand issues a backend credential for an app.
type CreateSecretKeyCommand struct {
	AppID string
}

// CreatedSecretKey carries the only copy of the secret. Ward keeps its
// digest.
type CreatedSecretKey struct {
	Key    *app.SecretKey
	Secret string
}

type CreateSecretKeyHandler struct {
	apps  app.Repository
	keys  app.SecretKeyRepository
	clock clock.Clock
}

func NewCreateSecretKeyHandler(apps app.Repository, keys app.SecretKeyRepository, clock clock.Clock) *CreateSecretKeyHandler {
	return &CreateSecretKeyHandler{apps: apps, keys: keys, clock: clock}
}

func (h *CreateSecretKeyHandler) Handle(ctx context.Context, cmd CreateSecretKeyCommand) (CreatedSecretKey, error) {
	a, err := getApp(ctx, h.apps, cmd.AppID)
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

// getApp treats a malformed ID as an unknown app.
func getApp(ctx context.Context, apps app.Repository, appID string) (*app.App, error) {
	id, err := app.ParseID(appID)
	if err != nil {
		return nil, err
	}
	return apps.Get(ctx, id)
}
