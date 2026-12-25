package apps

import (
	"context"
	"uuid"

	"github.com/luminyra/ward/internal/domain/activity"
	"github.com/luminyra/ward/internal/domain/app"
)

// CreateSecretKey issues a backend credential for the app AppID.
type CreateSecretKey struct {
	AppID uuid.UUID
	// ReadOnly makes one that only reads, which it stays.
	ReadOnly bool
	// By is the user who does it, or zero for the holder of the admin token.
	By uuid.UUID
}

type createSecretKey struct{ m *Manager }

func (h createSecretKey) Handle(ctx context.Context, c CreateSecretKey) (CreatedSecretKey, error) {
	m := h.m
	a, err := m.Apps.Get(ctx, c.AppID)
	if err != nil {
		return CreatedSecretKey{}, err
	}
	secret, kind := app.GenerateSecretKey(), app.SecretKeyCreated
	if c.ReadOnly {
		secret, kind = app.GenerateReadOnlyKey(), app.ReadOnlyKeyCreated
	}
	k, err := app.NewSecretKey(uuid.NewV7(), a.ID(), secret, m.Clock.Now())
	if err != nil {
		return CreatedSecretKey{}, err
	}
	if err := m.Tx.Tx(ctx, func(ctx context.Context) error {
		if err := m.Keys.Add(ctx, k); err != nil {
			return err
		}
		return m.Events.Add(ctx, m.keyEvent(ctx, k, c.By, kind))
	}); err != nil {
		return CreatedSecretKey{}, err
	}
	return CreatedSecretKey{Key: k, Secret: secret}, nil
}

// keyEvent is what was done to a secret key, and by whom.
func (m *Manager) keyEvent(ctx context.Context, k *app.SecretKey, by uuid.UUID, kind app.EventKind) *app.Event {
	return &app.Event{
		ID: uuid.NewV7(), AppID: k.AppID(), Kind: kind, UserID: by, At: m.Clock.Now(), Client: activity.ClientFrom(ctx), KeyHint: k.Hint(),
	}
}
