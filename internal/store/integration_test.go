//go:build integration

package store

import (
	"context"
	"database/sql"
	"encoding/json/jsontext"
	"errors"
	"os"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"uuid"

	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/luminyra/cask"
	"github.com/luminyra/ward/migrations"
)

func testStore(t *testing.T, now time.Time) *Store {
	t.Helper()
	dsn := os.Getenv("WARD_TEST_DATABASE_URL")
	if dsn == "" {
		t.Fatal("set WARD_TEST_DATABASE_URL or run make integration")
	}
	pool, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatal("cannot open integration database")
	}
	t.Cleanup(func() { _ = pool.Close() })
	db, err := cask.New(pool, cask.Config{Dialect: cask.Postgres, Now: func() time.Time { return now }})
	if err != nil || db.Migrate(t.Context(), migrations.Files) != nil {
		t.Fatal("cannot configure or migrate the integration database")
	}
	return New(db)
}

func TestSessionStore(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Microsecond)
	s := testStore(t, now)
	ctx := t.Context()
	tenant := Tenant{ID: uuid.NewV7(), Slug: "fixture-" + uuid.NewV7().String()[:12], Name: "Test", Status: Active}
	if err := s.Tenants.Insert(ctx, &tenant); err != nil {
		t.Fatal("cannot insert tenant")
	}
	if got, err := s.TenantBySlug(ctx, tenant.Slug); err != nil || got.ID != tenant.ID || got.Version != 1 {
		t.Fatal("tenant slug lookup failed")
	}
	user := User{
		ID: uuid.NewV7(), TenantID: tenant.ID, Email: "Example@ward.test", Status: Active,
		PasswordHash: "integration-fixture", PasswordChangedAt: now, MustChangePassword: true,
	}
	if err := s.Users.Insert(ctx, &user); err != nil {
		t.Fatal("cannot insert user")
	}
	if got, err := s.UserByEmail(ctx, tenant.ID, "example@WARD.test"); err != nil || got.ID != user.ID {
		t.Fatal("login did not use a case-insensitive email lookup")
	}
	if scopes, err := s.UserScopes(ctx, tenant.ID, user.ID); err != nil || len(scopes) != 0 {
		t.Fatal("cannot read unassigned user scopes")
	}

	ip := "127.0.0.1"
	session := Session{ID: uuid.NewV7(), TenantID: tenant.ID, UserID: user.ID, IP: &ip,
		LastUsedAt: now, IdleExpiresAt: now.Add(time.Hour), ExpiresAt: now.Add(2 * time.Hour)}
	hash := make([]byte, 32)
	copy(hash, session.ID[:])
	token := RefreshToken{Hash: hash, SessionID: session.ID}
	if err := s.DB.Tx(ctx, func(ctx context.Context) error {
		if _, err := s.LockTenant(ctx, tenant.ID); err != nil {
			return err
		}
		if _, err := s.LockUser(ctx, tenant.ID, user.ID); err != nil {
			return err
		}
		if err := s.Sessions.Insert(ctx, &session); err != nil {
			return err
		}
		return s.Refresh.Insert(ctx, &token)
	}); err != nil {
		t.Fatal("cannot create session and token")
	}
	if err := s.DB.Tx(ctx, func(ctx context.Context) error {
		got, err := s.LockRefresh(ctx, hash)
		if err == nil && (got.Session.ID != session.ID || got.UsedAt != nil || got.IP == nil || *got.IP != ip) {
			return errors.New("invalid locked refresh")
		}
		return err
	}); err != nil {
		t.Fatal("cannot lock refresh token and its session")
	}

	filter := cask.Args{"tenant_id": tenant.ID, "user_id": user.ID}
	order := cask.Sorts{"created": "created_at"}.Order("-created")
	page, err := Page(ctx, s.Sessions, filter, order, 1, "")
	if err != nil || len(page.Items) != 1 || page.Items[0].ID != session.ID {
		t.Fatal("cannot page through user sessions")
	}
	if ok, err := s.RevokeSession(ctx, session.ID, now, "logout"); err != nil || !ok {
		t.Fatal("session was not revoked")
	}
	if ok, err := s.RevokeSession(ctx, session.ID, now, "admin"); err != nil || ok {
		t.Fatal("session revocation was repeated")
	}
	audit := AuditEvent{ID: uuid.NewV7(), TenantID: &tenant.ID, ActorKind: "user", ActorID: &user.ID,
		Action: "session.revoked", TargetKind: "session", TargetID: &session.ID, Outcome: "success",
		IP: &ip, Detail: cask.JSON[jsontext.Value]{V: jsontext.Value(`{}`)}}
	if err := s.Audit.Insert(ctx, &audit); err != nil {
		t.Fatal("cannot insert audit fixture")
	}
	if err := s.Cleanup(ctx, now.Add(3*time.Hour), time.Minute, 24*time.Hour); err != nil {
		t.Fatal("cannot clean expired sessions")
	}
	if _, err := s.Sessions.Get(ctx, session.ID); !errors.Is(err, cask.ErrNotFound) {
		t.Fatal("expired session survived cleanup")
	}
	if _, err := s.Refresh.Get(ctx, hash); !errors.Is(err, cask.ErrNotFound) {
		t.Fatal("expired session still has a refresh token")
	}
	if _, err := s.Audit.Get(ctx, audit.ID); err != nil {
		t.Fatal("cleanup removed a live audit event")
	}
}

func TestLoginWindowAndClaim(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Microsecond)
	s := testStore(t, now)
	ctx := t.Context()
	key := uuid.NewV7().String()
	for attempt := range 6 {
		locked, err := s.RecordLoginFailure(ctx, key, now, 5, 15*time.Minute, 15*time.Minute)
		if err != nil || locked != (attempt == 4) {
			t.Fatalf("unexpected lock transition at failure %d", attempt+1)
		}
	}
	if locked, err := s.RecordLoginFailure(ctx, key, now.Add(15*time.Minute), 5, 15*time.Minute, 15*time.Minute); err != nil || locked {
		t.Fatal("the lock did not expire at the boundary")
	}
	failure, err := s.LoginFailure.Get(ctx, key)
	if err != nil || failure.Failures != 1 || failure.LockedUntil != nil {
		t.Fatal("the new login window was not reset")
	}

	var winners atomic.Int32
	var failures atomic.Int32
	var group sync.WaitGroup
	for range 8 {
		group.Go(func() {
			won, err := s.Claim(ctx, key, now.Add(time.Hour))
			if err != nil {
				failures.Add(1)
			}
			if won {
				winners.Add(1)
			}
		})
	}
	group.Wait()
	if winners.Load() != 1 || failures.Load() != 0 {
		t.Fatal("cluster job did not have exactly one claim winner")
	}
	if won, err := s.Claim(ctx, key, now.Add(-time.Hour)); won || !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal("an expired claim window was not rejected")
	}
}
