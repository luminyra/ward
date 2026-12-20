package apps

import (
	"context"
	"uuid"

	"github.com/luminyra/ward/internal/domain/app"
)

// CreateSecretKey issues a backend credential for the app AppID.
type CreateSecretKey struct{ AppID uuid.UUID }

type createSecretKey struct{ m *Manager }

func (h createSecretKey) Handle(ctx context.Context, c CreateSecretKey) (CreatedSecretKey, error) {
	m := h.m
	a, err := m.Apps.Get(ctx, c.AppID)
	if err != nil {
		return CreatedSecretKey{}, err
	}
	secret := app.GenerateSecretKey()
	k, err := app.NewSecretKey(uuid.NewV7(), a.ID(), secret, m.Clock.Now())
	if err != nil {
		return CreatedSecretKey{}, err
	}
	if err := m.Keys.Add(ctx, k); err != nil {
		return CreatedSecretKey{}, err
	}
	return CreatedSecretKey{Key: k, Secret: secret}, nil
}
