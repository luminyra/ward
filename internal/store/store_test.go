package store

import (
	"context"
	"database/sql"
	"errors"
	"testing"
	"time"
	"uuid"

	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/luminyra/cask"
)

func TestCanceledQueries(t *testing.T) {
	pool, err := sql.Open("pgx", "postgres://localhost/ward?sslmode=disable")
	if err != nil {
		t.Fatal("cannot open database handle")
	}
	t.Cleanup(func() { _ = pool.Close() })
	db, err := cask.New(pool, cask.Config{Dialect: cask.Postgres})
	if err != nil {
		t.Fatal("cannot configure cask")
	}
	s := New(db)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	id := uuid.NewV7()
	now := time.Now()
	check := func(err error) {
		t.Helper()
		if !errors.Is(err, context.Canceled) {
			t.Fatal("canceled operation did not return the context error")
		}
	}
	_, err = s.TenantBySlug(ctx, "fixture")
	check(err)
	_, err = s.UserByEmail(ctx, id, "unit@example.test")
	check(err)
	_, err = s.UserScopes(ctx, id, id)
	check(err)
	_, err = s.RecordLoginFailure(ctx, "fixture", now, 5, time.Minute, time.Minute)
	check(err)
	_, err = s.LockRefresh(ctx, make([]byte, 32))
	check(err)
	_, err = s.LockUser(ctx, id, id)
	check(err)
	_, err = s.LockTenant(ctx, id)
	check(err)
	_, err = s.RevokeSession(ctx, id, now, "admin")
	check(err)
	check(s.RevokeUserSessions(ctx, id, &id, now, "admin"))
	_, err = s.Claim(ctx, "unit", now)
	check(err)
	_, err = s.ListPublishedKeys(ctx, now)
	check(err)
	_, err = s.LockOpenKey(ctx)
	check(err)
	check(s.Cleanup(ctx, now, time.Minute, time.Hour))
	for _, size := range []int32{0, 1} {
		_, err = Page(ctx, s.Sessions, cask.Args{"user_id": id}, cask.Sorts{"created": "created_at"}.Order("-created"), size, "")
		check(err)
	}
}
