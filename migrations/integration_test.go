//go:build integration

package migrations

import (
	"database/sql"
	"os"
	"testing"

	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/luminyra/cask"
)

func TestMigratePostgres(t *testing.T) {
	dsn := os.Getenv("WARD_TEST_DATABASE_URL")
	if dsn == "" {
		t.Fatal("set WARD_TEST_DATABASE_URL or run make integration")
	}
	pool, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatal("could not open the integration database")
	}
	defer pool.Close()
	db, err := cask.New(pool, cask.Config{Dialect: cask.Postgres})
	if err != nil {
		t.Fatal("could not configure the PostgreSQL dialect")
	}
	for range 2 {
		if err := db.Migrate(t.Context(), Files); err != nil {
			t.Fatal("could not apply or verify the ward migration")
		}
	}
	rows, err := db.Get[int](t.Context(), `
		SELECT count(*) FROM pg_tables
		WHERE schemaname = current_schema() AND tablename IN (
			'tenants', 'users', 'roles', 'user_roles', 'service_accounts', 'sessions',
			'refresh_tokens', 'signing_keys', 'login_failures', 'audit_events', 'tick_claims',
			'dove_outbox', 'dove_outbox_lanes', 'dove_outbox_dedup'
		)`)
	if err != nil || rows != 14 {
		t.Fatal("the migration did not create all ward and outbox tables")
	}
}
