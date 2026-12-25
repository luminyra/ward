package apps

import (
	"context"
	"uuid"

	"github.com/luminyra/ward/internal/domain/app"
)

// RevokeSecretKey stops the key KeyID of the app AppID from authenticating. By
// is the user who does it, or zero for the holder of the admin token.
type RevokeSecretKey struct{ AppID, KeyID, By uuid.UUID }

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
	err = m.Tx.Tx(ctx, func(ctx context.Context) error {
		var news bool
		if err := m.Keys.Update(ctx, a.ID(), c.KeyID, func(k *app.SecretKey) error {
			news = k.RevokedAt() == nil
			k.Revoke(m.Clock.Now())
			revoked = k
			return nil
		}); err != nil || !news {
			return err
		}
		return m.Events.Add(ctx, m.keyEvent(ctx, revoked, c.By, app.SecretKeyRevoked))
	})
	if err != nil {
		return nil, err
	}
	return revoked, nil
}
