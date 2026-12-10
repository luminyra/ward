// Package store declares Ward's cask tables and authentication queries.
package store

import (
	"context"
	"encoding/json/jsontext"
	"time"
	"uuid"

	"github.com/luminyra/cask"
)

const (
	Active    = "active"
	Disabled  = "disabled"
	Suspended = "suspended"
)

type Tenant struct {
	ID        uuid.UUID `db:"id,pk"`
	Slug      string    `db:"slug"`
	Name      string    `db:"name"`
	Status    string    `db:"status"`
	CreatedAt time.Time `db:"created_at,created"`
	UpdatedAt time.Time `db:"updated_at,updated"`
	Version   int64     `db:"version,version"`
}

type User struct {
	ID                 uuid.UUID `db:"id,pk"`
	TenantID           uuid.UUID `db:"tenant_id"`
	Email              string    `db:"email"`
	DisplayName        string    `db:"display_name"`
	Status             string    `db:"status"`
	PasswordHash       string    `db:"password_hash"`
	PasswordChangedAt  time.Time `db:"password_changed_at"`
	MustChangePassword bool      `db:"must_change_password"`
	CreatedAt          time.Time `db:"created_at,created"`
	UpdatedAt          time.Time `db:"updated_at,updated"`
	Version            int64     `db:"version,version"`
}

type UserRole struct {
	UserID    uuid.UUID `db:"user_id,pk"`
	RoleID    uuid.UUID `db:"role_id,pk"`
	CreatedAt time.Time `db:"created_at,created"`
}

type Session struct {
	ID            uuid.UUID  `db:"id,pk"`
	TenantID      uuid.UUID  `db:"tenant_id"`
	UserID        uuid.UUID  `db:"user_id"`
	CreatedAt     time.Time  `db:"created_at,created"`
	LastUsedAt    time.Time  `db:"last_used_at"`
	IdleExpiresAt time.Time  `db:"idle_expires_at"`
	ExpiresAt     time.Time  `db:"expires_at"`
	RevokedAt     *time.Time `db:"revoked_at"`
	RevokeReason  *string    `db:"revoke_reason"`
	UserAgent     string     `db:"user_agent"`
	IP            *string    `db:"ip"`
}

type RefreshToken struct {
	Hash      []byte     `db:"hash,pk"`
	SessionID uuid.UUID  `db:"session_id"`
	CreatedAt time.Time  `db:"created_at,created"`
	UsedAt    *time.Time `db:"used_at"`
}

type SigningKey struct {
	KID        string     `db:"kid,pk"`
	Algorithm  string     `db:"alg"`
	PrivateEnc []byte     `db:"private_enc"`
	NotBefore  time.Time  `db:"not_before"`
	NotAfter   *time.Time `db:"not_after"`
	CreatedAt  time.Time  `db:"created_at,created"`
}

type LoginFailure struct {
	Key         string     `db:"key,pk"`
	Failures    int        `db:"failures"`
	WindowStart time.Time  `db:"window_start"`
	LockedUntil *time.Time `db:"locked_until"`
}

type AuditEvent struct {
	ID         uuid.UUID                 `db:"id,pk"`
	TenantID   *uuid.UUID                `db:"tenant_id"`
	ActorKind  string                    `db:"actor_kind"`
	ActorID    *uuid.UUID                `db:"actor_id"`
	Action     string                    `db:"action"`
	TargetKind string                    `db:"target_kind"`
	TargetID   *uuid.UUID                `db:"target_id"`
	Outcome    string                    `db:"outcome"`
	IP         *string                   `db:"ip"`
	Detail     cask.JSON[jsontext.Value] `db:"detail"`
	CreatedAt  time.Time                 `db:"created_at,created"`
}

// Store owns the table plans on a single cask database.
type Store struct {
	DB           *cask.DB
	Tenants      *cask.Table[Tenant]
	Users        *cask.Table[User]
	UserRoles    *cask.Table[UserRole]
	Sessions     *cask.Table[Session]
	Refresh      *cask.Table[RefreshToken]
	SigningKeys  *cask.Table[SigningKey]
	LoginFailure *cask.Table[LoginFailure]
	Audit        *cask.Table[AuditEvent]
}

func New(db *cask.DB) *Store {
	return &Store{
		DB:           db,
		Tenants:      db.Table[Tenant]("tenants"),
		Users:        db.Table[User]("users"),
		UserRoles:    db.Table[UserRole]("user_roles"),
		Sessions:     db.Table[Session]("sessions"),
		Refresh:      db.Table[RefreshToken]("refresh_tokens"),
		SigningKeys:  db.Table[SigningKey]("signing_keys"),
		LoginFailure: db.Table[LoginFailure]("login_failures"),
		Audit:        db.Table[AuditEvent]("audit_events"),
	}
}

// Page applies Ward's default page size and forwards the cask cursor unchanged.
func Page[T any](ctx context.Context, table *cask.Table[T], filter any, order cask.Ordering, size int32, cursor string) (cask.Page[T], error) {
	if size == 0 {
		size = 50
	}
	return table.Page(ctx, filter, order, cask.Limit(int(size)), cask.After(cursor))
}
