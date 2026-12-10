package store

import (
	"context"
	"time"
	"uuid"

	"github.com/luminyra/cask"
)

// ClientCredential is the scalar projection needed to authenticate a service.
type ClientCredential struct {
	ID                 uuid.UUID  `db:"id"`
	TenantID           uuid.UUID  `db:"tenant_id"`
	SecretHash         []byte     `db:"secret_hash"`
	PreviousSecretHash []byte     `db:"previous_secret_hash"`
	PreviousExpiresAt  *time.Time `db:"previous_expires_at"`
	Active             bool       `db:"active"`
	LastUsedAt         *time.Time `db:"last_used_at"`
}

func (s *Store) ClientByID(ctx context.Context, clientID string) (ClientCredential, error) {
	return s.DB.Get[ClientCredential](ctx, `
		SELECT a.id, a.tenant_id, a.secret_hash, a.previous_secret_hash, a.previous_expires_at,
		       a.status = 'active' AND t.status = 'active' AS active, a.last_used_at
		FROM service_accounts AS a JOIN tenants AS t ON t.id = a.tenant_id
		WHERE a.client_id = @client_id
	`, cask.Args{"client_id": clientID})
}

func (s *Store) ClientScopes(ctx context.Context, id uuid.UUID) ([]string, error) {
	return s.DB.List[string](ctx, `
		SELECT unnest(scopes) FROM service_accounts WHERE id = @id
	`, cask.Args{"id": id})
}

// MarkClientUsed only writes once per minute, including concurrent grants.
func (s *Store) MarkClientUsed(ctx context.Context, id uuid.UUID, now time.Time) error {
	_, err := s.DB.Exec(ctx, `
		UPDATE service_accounts SET last_used_at = @now
		WHERE id = @id AND (last_used_at IS NULL OR last_used_at <= @cutoff)
	`, cask.Args{"id": id, "now": now, "cutoff": now.Add(-time.Minute)})
	return err
}
