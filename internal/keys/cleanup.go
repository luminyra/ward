package keys

import (
	"context"
	"errors"
	"time"

	"github.com/luminyra/ward/internal/store"
)

func (m *Manager) cleanup(ctx context.Context, lockoutWindow, auditRetention time.Duration) error {
	if err := m.store.DB.Tx(ctx, func(ctx context.Context) error {
		if err := m.store.Cleanup(ctx, m.now(), lockoutWindow, auditRetention); err != nil {
			return err
		}
		rows, err := m.store.LockKeysEncryptedByPrevious(ctx)
		if err != nil {
			return err
		}
		for _, row := range rows {
			if err := m.reencrypt(&row); err != nil {
				return err
			}
			if err := m.store.SigningKeys.Update(ctx, &row, &row.PrivateEnc); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		return errors.New("ward: signing key and record cleanup failed")
	}
	return nil
}

func (m *Manager) reencrypt(row *store.SigningKey) error {
	encoded, previous, err := m.cipher.Open(row.KID, row.PrivateEnc)
	if err != nil {
		return errKeyMaterial
	}
	defer clear(encoded)
	if previous {
		row.PrivateEnc = m.cipher.Seal(row.KID, encoded)
	}
	return nil
}
