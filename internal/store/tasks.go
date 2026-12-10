package store

import (
	"context"
	"time"

	"github.com/luminyra/cask"
	"github.com/luminyra/tick"
)

var _ tick.Claimer = (*Store)(nil)

// Claim uses one PostgreSQL snapshot and clock reading for both the insert and
// the expiry check, so a conflict and a closed window are distinguishable.
func (s *Store) Claim(ctx context.Context, key string, expires time.Time) (bool, error) {
	result, err := s.DB.Get[struct {
		Won     bool
		Expired bool
	}](ctx, `
		WITH claimed AS (
			INSERT INTO tick_claims (key, expires_at)
			SELECT @key, @expires::timestamptz WHERE @expires > now()
			ON CONFLICT (key) DO NOTHING
			RETURNING 1
		)
		SELECT EXISTS (SELECT FROM claimed) AS won, @expires <= now() AS expired
	`, cask.Args{"key": key, "expires": expires})
	if err != nil {
		return false, err
	}
	if result.Expired {
		return false, context.DeadlineExceeded
	}
	return result.Won, nil
}

// ListPublishedKeys includes future signing keys as soon as they are published.
func (s *Store) ListPublishedKeys(ctx context.Context, now time.Time) ([]SigningKey, error) {
	return s.DB.List[SigningKey](ctx, `
		SELECT * FROM signing_keys
		WHERE not_after IS NULL OR not_after > @now
		ORDER BY not_before, kid
	`, cask.Args{"now": now})
}

// LockOpenKey locks the signing key without a scheduled end for a rotation.
func (s *Store) LockOpenKey(ctx context.Context) (SigningKey, error) {
	return s.DB.Get[SigningKey](ctx, `SELECT * FROM signing_keys WHERE not_after IS NULL FOR UPDATE`)
}

// Cleanup removes expired data in one transaction. Session deletion also
// removes its refresh tokens through the foreign key.
func (s *Store) Cleanup(ctx context.Context, now time.Time, lockoutWindow, auditRetention time.Duration) error {
	return s.DB.Tx(ctx, func(ctx context.Context) error {
		_, err := s.DB.Exec(ctx, `
			WITH expired_sessions AS (
				DELETE FROM sessions WHERE idle_expires_at <= @now OR expires_at <= @now
			), expired_failures AS (
				DELETE FROM login_failures WHERE window_start <= @login_cutoff
				AND (locked_until IS NULL OR locked_until <= @now)
			), expired_claims AS (
				DELETE FROM tick_claims WHERE expires_at < @claim_cutoff
			), expired_audit AS (
				DELETE FROM audit_events WHERE created_at < @audit_cutoff
			)
			DELETE FROM signing_keys WHERE not_after < @key_cutoff
		`, cask.Args{
			"now": now, "login_cutoff": now.Add(-lockoutWindow), "claim_cutoff": now.Add(-48 * time.Hour),
			"audit_cutoff": now.Add(-auditRetention), "key_cutoff": now.Add(-24 * time.Hour),
		})
		return err
	})
}

// LockKeysEncryptedByPrevious returns the rows that still use key slot 1.
func (s *Store) LockKeysEncryptedByPrevious(ctx context.Context) ([]SigningKey, error) {
	return s.DB.List[SigningKey](ctx, `
		SELECT * FROM signing_keys
		WHERE substring(private_enc FROM 2 FOR 1) = decode('01', 'hex')
		FOR UPDATE
	`)
}
