package store

import (
	"context"
	"errors"
	"time"
	"uuid"

	"github.com/luminyra/cask"
)

// TenantBySlug finds a tenant by its unique login slug.
func (s *Store) TenantBySlug(ctx context.Context, slug string) (Tenant, error) {
	return s.DB.Get[Tenant](ctx, `SELECT * FROM tenants WHERE slug = @slug`, cask.Args{"slug": slug})
}

// UserByEmail follows the case-insensitive unique index used for tenant logins.
func (s *Store) UserByEmail(ctx context.Context, tenant uuid.UUID, email string) (User, error) {
	return s.DB.Get[User](ctx, `
		SELECT * FROM users WHERE tenant_id = @tenant AND lower(email) = lower(@email)
	`, cask.Args{"tenant": tenant, "email": email})
}

// UserScopes reads the scope entries of the user's assigned roles.
func (s *Store) UserScopes(ctx context.Context, tenant, user uuid.UUID) ([]string, error) {
	return s.DB.List[string](ctx, `
		SELECT unnest(r.scopes)
		FROM user_roles AS ur
		JOIN roles AS r ON r.id = ur.role_id
		WHERE ur.user_id = @user AND r.tenant_id = @tenant
	`, cask.Args{"user": user, "tenant": tenant})
}

// RecordLoginFailure advances a login window while the database holds the row lock.
// An attempt cannot extend an existing lock or emit a second lock event.
func (s *Store) RecordLoginFailure(ctx context.Context, key string, now time.Time, threshold int, window, duration time.Duration) (bool, error) {
	locked, err := s.DB.Get[bool](ctx, `
		INSERT INTO login_failures AS f (key, failures, window_start, locked_until)
		VALUES (@key, 1, @now, CASE WHEN @threshold::integer = 1 THEN @until::timestamptz END)
		ON CONFLICT (key) DO UPDATE SET
			failures = CASE WHEN f.window_start <= @cutoff THEN 1 ELSE f.failures + 1 END,
			window_start = CASE WHEN f.window_start <= @cutoff THEN @now ELSE f.window_start END,
			locked_until = CASE
				WHEN (CASE WHEN f.window_start <= @cutoff THEN 1 ELSE f.failures + 1 END) >= @threshold
				THEN @until END
		WHERE f.locked_until IS NULL OR f.locked_until <= @now
		RETURNING locked_until IS NOT NULL
	`, cask.Args{"key": key, "now": now, "threshold": threshold, "cutoff": now.Add(-window), "until": now.Add(duration)})
	if errors.Is(err, cask.ErrNotFound) {
		return false, nil
	}
	return locked, err
}

// LockedRefresh holds the session row and the presented refresh token until the
// caller's transaction finishes.
type LockedRefresh struct {
	Session
	UsedAt *time.Time `db:"used_at"`
}

func (s *Store) LockRefresh(ctx context.Context, hash []byte) (LockedRefresh, error) {
	return s.DB.Get[LockedRefresh](ctx, `
		SELECT s.*, r.used_at
		FROM refresh_tokens AS r JOIN sessions AS s ON s.id = r.session_id
		WHERE r.hash = @hash
		FOR UPDATE OF s, r
	`, cask.Args{"hash": hash})
}

func (s *Store) LockUser(ctx context.Context, tenant, id uuid.UUID) (User, error) {
	return s.DB.Get[User](ctx, `
		SELECT * FROM users WHERE id = @id AND tenant_id = @tenant FOR UPDATE
	`, cask.Args{"tenant": tenant, "id": id})
}

func (s *Store) LockTenant(ctx context.Context, tenant uuid.UUID) (Tenant, error) {
	return s.DB.Get[Tenant](ctx, `SELECT * FROM tenants WHERE id = @tenant FOR UPDATE`, cask.Args{"tenant": tenant})
}

// RevokeSession records the first revocation of a session.
func (s *Store) RevokeSession(ctx context.Context, id uuid.UUID, now time.Time, reason string) (bool, error) {
	count, err := s.Sessions.UpdateWhere(ctx, cask.Args{"id": id, "revoked_at": nil}, cask.Args{"revoked_at": now, "revoke_reason": reason})
	return count != 0, err
}

// RevokeUserSessions revokes active sessions belonging to a single user.
func (s *Store) RevokeUserSessions(ctx context.Context, user uuid.UUID, keep *uuid.UUID, now time.Time, reason string) error {
	_, err := s.DB.Exec(ctx, `
		UPDATE sessions SET revoked_at = @now, revoke_reason = @reason
		WHERE user_id = @user AND revoked_at IS NULL AND (@keep::uuid IS NULL OR id <> @keep)
	`, cask.Args{"user": user, "keep": keep, "now": now, "reason": reason})
	return err
}
