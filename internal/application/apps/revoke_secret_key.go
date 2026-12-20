package apps

import (
	"context"
	"uuid"

	"github.com/luminyra/ward/internal/domain/app"
)

// RevokeSecretKey stops the key KeyID of the app AppID from authenticating.
type RevokeSecretKey struct{ AppID, KeyID uuid.UUID }

type revokeSecretKey struct{ m *Manager }

func (h revokeSecretKey) Handle(ctx context.Context, c RevokeSecretKey) (*app.SecretKey, error) {
	m := h.m
	a, err := m.Apps.Get(ctx, c.AppID)
	if err != nil {
		return nil, err
	}
	var revoked *app.SecretKey
	defer func() {
		if revoked != nil {
			m.Cache.ForgetSecretKey(revoked.Digest())
		}
	}()
	err = m.Keys.Update(ctx, a.ID(), c.KeyID, func(k *app.SecretKey) error {
		k.Revoke(m.Clock.Now())
		revoked = k
		return nil
	})
	if err != nil {
		return nil, err
	}
	return revoked, nil
}
