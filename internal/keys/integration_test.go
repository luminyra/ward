//go:build integration

package keys

import (
	"context"
	"database/sql"
	"errors"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"
	"uuid"

	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/luminyra/cask"
	"github.com/luminyra/ward/internal/store"
	"github.com/luminyra/ward/migrations"
)

func TestRotationTransaction(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Microsecond)
	db := openKeyStore(t, func() time.Time { return now })
	first := New(db, testCipher(t), "EdDSA", func() time.Time { return now })
	second := New(db, testCipher(t), "EdDSA", func() time.Time { return now })
	if err := first.Bootstrap(t.Context()); err != nil {
		t.Fatal("cannot initialize the first replica")
	}
	if err := second.Bootstrap(t.Context()); err != nil || second.Ring().Active() != first.Ring().Active() {
		t.Fatal("second replica did not load the existing key")
	}
	before := first.Ring().Active()
	// The comparison against the open key's not_before is strict.
	now = now.Add(rotationAge)
	noRotation := func(context.Context, string) error {
		t.Error("rotation unexpectedly occurred")
		return errors.New("unexpected rotation")
	}
	if err := first.Rotate(t.Context(), noRotation); err != nil {
		t.Fatal("rotation must wait until the key is older than 30 days")
	}
	now = now.Add(time.Hour)
	failure := func(context.Context, string) error { return errors.New("audit fixture failure") }
	if err := first.Rotate(t.Context(), failure); err == nil {
		t.Fatal("rotation must fail when its audit write fails")
	}
	if rows, err := db.ListPublishedKeys(t.Context(), now); err != nil || len(rows) != 1 || rows[0].KID != before || rows[0].NotAfter != nil {
		t.Fatal("failed rotation changed persisted signing keys")
	}

	var issued string
	if err := first.Rotate(t.Context(), func(ctx context.Context, kid string) error {
		if db.DB.TxOf(ctx) == nil {
			return errors.New("missing audit transaction")
		}
		issued = kid
		return nil
	}); err != nil || issued == "" || issued == before {
		t.Fatal("rotation did not persist a successor in the audit transaction")
	}
	if err := second.Reload(t.Context()); err != nil || second.Ring().Active() != before {
		t.Fatal("the successor did not wait until its activation time")
	}
	now = now.Add(publishLead)
	if err := first.Reload(t.Context()); err != nil || first.Ring().Active() != issued {
		t.Fatal("the successor did not become active")
	}
	now = now.Add(publishTail - publishLead)
	if err := second.Reload(t.Context()); err != nil || second.Ring().Active() != issued {
		t.Fatal("replica did not switch to the new key")
	}
	if _, err := second.Ring().Key(t.Context(), before, "EdDSA"); err == nil {
		t.Fatal("the retired key was still published")
	}
	now = now.Add(24*time.Hour + time.Second)
	if err := first.cleanup(t.Context(), time.Minute, 24*time.Hour); err != nil {
		t.Fatal("cleanup failed after rotation")
	}
	if _, err := db.SigningKeys.Get(t.Context(), before); !errors.Is(err, cask.ErrNotFound) {
		t.Fatal("the retired key was not cleaned up")
	}
}

func openKeyStore(t *testing.T, now func() time.Time) *store.Store {
	t.Helper()
	dsn := os.Getenv("WARD_TEST_DATABASE_URL")
	u, err := url.Parse(dsn)
	if err != nil || dsn == "" {
		t.Fatal("set WARD_TEST_DATABASE_URL or run make integration")
	}
	root, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatal("cannot open the integration database")
	}
	t.Cleanup(func() { _ = root.Close() })
	schema := "keys_" + strings.ReplaceAll(uuid.NewV7().String(), "-", "")
	if _, err := root.ExecContext(t.Context(), "CREATE SCHEMA "+schema); err != nil {
		t.Fatal("cannot isolate the keys integration schema")
	}
	t.Cleanup(func() {
		if _, err := root.ExecContext(context.Background(), "DROP SCHEMA "+schema+" CASCADE"); err != nil {
			t.Error("cannot remove the keys integration schema")
		}
	})
	params := u.Query()
	params.Set("search_path", schema)
	u.RawQuery = params.Encode()
	pool, err := sql.Open("pgx", u.String())
	if err != nil {
		t.Fatal("cannot open the isolated integration schema")
	}
	t.Cleanup(func() { _ = pool.Close() })
	db, err := cask.New(pool, cask.Config{Dialect: cask.Postgres, Now: now})
	if err != nil || db.Migrate(t.Context(), migrations.Files) != nil {
		t.Fatal("cannot migrate the isolated integration schema")
	}
	return store.New(db)
}
