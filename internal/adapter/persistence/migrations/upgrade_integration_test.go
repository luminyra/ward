//go:build integration

package migrations_test

import (
	"strconv"
	"testing"
	"testing/fstest"

	"github.com/luminyra/cask"
	"github.com/luminyra/cask/casktest"
	"github.com/luminyra/ward/internal/adapter/persistence/migrations"
)

// TestUpgradeGivesAPoolItsStrictestPolicy upgrades the apps of v0.32, which had
// a policy each.
func TestUpgradeGivesAPoolItsStrictestPolicy(t *testing.T) {
	released := fstest.MapFS{}
	for _, name := range []string{"0001_init.sql", "0002_admission.sql"} {
		data, err := migrations.FS.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		released[name] = &fstest.MapFile{Data: data}
	}
	db := casktest.Open(t, "WARD_TEST_DATABASE_URL", released)
	for i, policies := range [][]string{{"open", "open"}, {"open", "invite_only"}, {"invite_only", "closed", "open"}, {"open"}} {
		for _, p := range policies {
			if _, err := db.Pool().ExecContext(t.Context(), `
WITH pool AS (INSERT INTO pools (id) VALUES (lpad($1::text, 32, '0')::uuid) ON CONFLICT DO NOTHING)
INSERT INTO apps (id, pool_id, name, created_at, admission) VALUES (gen_random_uuid(), lpad($1::text, 32, '0')::uuid, 'app', now(), $2)`, strconv.Itoa(i), p); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := db.Migrate(t.Context(), migrations.FS); err != nil {
		t.Fatal(err)
	}
	var got string
	if err := db.Pool().QueryRowContext(t.Context(), `SELECT string_agg(admission, ' ' ORDER BY pool_id) FROM apps`).Scan(&got); err != nil {
		t.Fatal(err)
	}
	if want := "open open invite_only invite_only closed closed closed open"; got != want {
		t.Fatalf("policies %q, want %q", got, want)
	}
}

// TestUpgradeLimitsNoUsernames upgrades a username that was chosen before ward
// kept when: nothing limits it, and nobody knows that it was chosen.
func TestUpgradeLimitsNoUsernames(t *testing.T) {
	released := fstest.MapFS{}
	for _, name := range []string{"0001_init.sql", "0002_admission.sql", "0003_invitation_outbox.sql", "0004_pool_admission.sql"} {
		data, err := migrations.FS.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		released[name] = &fstest.MapFile{Data: data}
	}
	db := casktest.Open(t, "WARD_TEST_DATABASE_URL", released)
	if _, err := db.Pool().ExecContext(t.Context(), `
INSERT INTO pools (id) VALUES ('00000000-0000-0000-0000-000000000001');
INSERT INTO apps (id, pool_id, name, created_at) SELECT gen_random_uuid(), id, 'shop', now() FROM pools;
INSERT INTO users (id, pool_id, display_name, password_hash, status, created_at, updated_at, version)
    SELECT gen_random_uuid(), id, 'Ada', 'fixture', 'active', now(), now(), 1 FROM pools;
INSERT INTO identifiers (user_id, kind, pool_id, value, key) SELECT id, 'username', pool_id, 'Ada', 'ada' FROM users;`); err != nil {
		t.Fatal(err)
	}
	if err := db.Migrate(t.Context(), migrations.FS); err != nil {
		t.Fatal(err)
	}
	var free bool
	if err := db.Pool().QueryRowContext(t.Context(), `
SELECT a.username_change_interval = 0 AND a.username_hold = 0 AND a.reserved_usernames = '' AND u.username_chosen_at IS NULL AND i.value = 'Ada'
FROM apps a JOIN users u USING (pool_id) JOIN identifiers i ON i.user_id = u.id`).Scan(&free); err != nil || !free {
		t.Fatalf("free %t, %v", free, err)
	}
}

// TestUpgrade keeps the account and session of a v0.29.0 database
// across an upgrade and a second startup with no pending migrations.
func TestUpgrade(t *testing.T) {
	ctx := t.Context()
	const name = "0001_init.sql"
	const checksum = "e279521e4a95916e684c9178220019f4588ca76398458a0bbc35b35fd7d56411"
	scripts, err := cask.Migrations(migrations.FS)
	if err != nil {
		t.Fatal(err)
	}
	if len(scripts) == 0 || scripts[0].Name != name || scripts[0].Checksum != checksum {
		t.Fatal("v0.29.0 baseline changed: append a migration instead")
	}
	initial, err := migrations.FS.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	db := casktest.Open(t, "WARD_TEST_DATABASE_URL", fstest.MapFS{name: {Data: initial}})
	if _, err := db.Pool().ExecContext(ctx, `
INSERT INTO pools (id) VALUES ('00000000-0000-0000-0000-000000000001');
INSERT INTO apps (id, pool_id, name, created_at)
    SELECT gen_random_uuid(), id, 'shop', now() FROM pools;
INSERT INTO users (id, pool_id, display_name, password_hash, status, created_at, updated_at, version)
    SELECT gen_random_uuid(), id, 'Ada', 'fixture', 'active', now(), now(), 1 FROM pools;
INSERT INTO sessions (id, app_id, user_id, token_digest, token_expires_at, created_at, expires_at)
    SELECT gen_random_uuid(), a.id, u.id, sha256('fixture'), now()+interval '1 day', now(), now()+interval '1 day'
    FROM apps a JOIN users u USING (pool_id);`); err != nil {
		t.Fatal(err)
	}
	for start := range 2 {
		if err := db.Migrate(ctx, migrations.FS); err != nil {
			t.Fatal(err)
		}
		var preserved bool
		if err := db.Pool().QueryRowContext(ctx, `
SELECT count(*) = 1
FROM sessions s JOIN users u ON u.id = s.user_id JOIN apps a ON a.id = s.app_id
WHERE a.pool_id = u.pool_id AND a.name = 'shop' AND u.display_name = 'Ada'
  AND u.status = 'active' AND s.token_digest = sha256('fixture') AND s.ended_at IS NULL`).Scan(&preserved); err != nil {
			t.Fatal(err)
		}
		if !preserved {
			t.Fatalf("startup %d lost the account and session", start+1)
		}
	}
}
