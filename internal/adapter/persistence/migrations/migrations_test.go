package migrations_test

import (
	"database/sql"
	"io/fs"
	"maps"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/luminyra/cask"
	"github.com/luminyra/dove/outbox"
	"github.com/luminyra/hail"
	"github.com/luminyra/resil"
	"github.com/luminyra/ward/internal/adapter/persistence/migrations"
)

var (
	createTable = regexp.MustCompile(`(?m)^CREATE TABLE IF NOT EXISTS (\w+) \((.*)\);?$`)
	addColumn   = regexp.MustCompile(`(?m)^ALTER TABLE (\w+) ADD COLUMN (.*);$`)
	createIndex = regexp.MustCompile(`(?m)^CREATE INDEX IF NOT EXISTS (\w+) .*$`)
	dropIndex   = regexp.MustCompile(`(?m)^DROP INDEX IF EXISTS (\w+);$`)
)

// outboxSchema returns the columns of each table that the SQL creates or
// adds, and the statements of the indexes it creates and does not drop.
func outboxSchema(sql string) (map[string][]string, []string) {
	columns := map[string][]string{}
	for _, m := range createTable.FindAllStringSubmatch(sql, -1) {
		for column := range strings.SplitSeq(m[2], ", ") {
			columns[m[1]] = append(columns[m[1]], column)
		}
	}
	for _, m := range addColumn.FindAllStringSubmatch(sql, -1) {
		columns[m[1]] = append(columns[m[1]], m[2])
	}
	dropped := map[string]bool{}
	for _, m := range dropIndex.FindAllStringSubmatch(sql, -1) {
		dropped[m[1]] = true
	}
	var indexes []string
	for _, m := range createIndex.FindAllStringSubmatch(sql, -1) {
		if !dropped[m[1]] {
			indexes = append(indexes, strings.TrimSuffix(m[0], ";"))
		}
	}
	slices.Sort(indexes)
	return columns, indexes
}

// frozen are the checksums of the migrations. Add one with each new file, and
// never change one that was released: add a migration instead.
var frozen = map[string]string{
	"0001_init.sql":               "e279521e4a95916e684c9178220019f4588ca76398458a0bbc35b35fd7d56411",
	"0002_admission.sql":          "337f5f8e5a78b27245ebb2be41598f4338e5f243ef9a0113a3de740157e211c6",
	"0003_invitation_outbox.sql":  "30155b168e447477bab8b656d4ae5ef5b5868c75edea1dbdb04b01e7969ada2b",
	"0004_pool_admission.sql":     "c0620961b5cf6a6ac0af2ec417b6afa823cc82328b5bb15134edabce6e87e60d",
	"0005_username_policy.sql":    "580423e2b567ccd2724c24237268b5520106e6b08e7cb369d798d5da4de2b94d",
	"0006_device_logins.sql":      "5b738fd4776b320151d55667bf7c2b69b4107dd846f7c31e97481e25daab8a79",
	"0007_reports.sql":            "d930b69a8d92a44aba458d63f9caffd787aa75032515b829cc89a22bf33e5456",
	"0008_sign_in_policies.sql":   "035960fa6e58e9919b9050c7335439990549bbb4847438b2528670541de42eb1",
	"0009_given_usernames.sql":    "5d3e6bcc3f0647696de40ccf3a1ec9b7d67bb152752e1a44b698a5b7c2a07b7b",
	"0010_oauth_clients.sql":      "a84ca1c4866f20a6abed45be3b482d7f10d01b447a247ea43b362bc9ff71eeac",
	"0011_code_organizations.sql": "a60118d1fc81d3e3a172cb7cebc7dbb57d6e1f1465401bff10de42ac34ca2ae3",
}

func TestReleasedMigrationsAreFrozen(t *testing.T) {
	scripts, err := cask.Migrations(migrations.FS)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, s := range scripts {
		got[s.Name] = s.Checksum
	}
	for _, name := range slices.Sorted(maps.Keys(got)) {
		if frozen[name] != got[name] {
			t.Errorf("%s has the checksum %s, want %q: deployed databases refuse a migration that changed, comments included; add a new one", name, got[name], frozen[name])
		}
	}
	for name := range frozen {
		if got[name] == "" {
			t.Errorf("%s is gone", name)
		}
	}
}

// schemaSQL returns every migration, in the order they are applied.
func schemaSQL(t *testing.T) string {
	t.Helper()
	names, err := fs.Glob(migrations.FS, "*.sql")
	if err != nil {
		t.Fatal(err)
	}
	var all strings.Builder
	for _, name := range names {
		b, err := fs.ReadFile(migrations.FS, name)
		if err != nil {
			t.Fatal(err)
		}
		all.Write(b)
	}
	return all.String()
}

// The outbox tables are copied from dove, so they must follow its schema
// when dove changes it: add a migration with the statements it gives.
func TestOutboxTablesMatchDove(t *testing.T) {
	gotColumns, all := outboxSchema(schemaSQL(t))
	// The file holds other tables' indexes too.
	var gotIndexes []string
	for _, index := range all {
		if strings.HasPrefix(index, "CREATE INDEX IF NOT EXISTS dove_outbox_") {
			gotIndexes = append(gotIndexes, index)
		}
	}
	wantColumns, wantIndexes := outboxSchema(outbox.Schema(outbox.Postgres))
	if len(wantColumns) == 0 {
		t.Fatal("found no tables in dove's schema")
	}
	for _, table := range slices.Sorted(maps.Keys(wantColumns)) {
		got, want := slices.Sorted(slices.Values(gotColumns[table])), slices.Sorted(slices.Values(wantColumns[table]))
		if !slices.Equal(got, want) {
			t.Errorf("%s:\n got  %q\n want %q", table, got, want)
		}
	}
	if !slices.Equal(gotIndexes, wantIndexes) {
		t.Errorf("indexes:\n got  %q\n want %q", gotIndexes, wantIndexes)
	}
}

// The outboxes of events and invitations are dove's too, under tables of their
// own.
func TestOtherOutboxesMatchDove(t *testing.T) {
	b := schemaSQL(t)
	for _, table := range []string{"event_outbox", "invitation_outbox"} {
		box, err := outbox.New(new(sql.DB), outbox.Config{Table: table, Dialect: outbox.Postgres})
		if err != nil {
			t.Fatal(err)
		}
		for _, stmt := range box.Schema() {
			if !strings.Contains(b, stmt+";") {
				t.Errorf("missing %s", stmt)
			}
		}
	}
}

// The webhook and text queues and the rate limit counters are hail's and resil's
// tables, written out in the migrations, which must follow with a new one when
// either library changes its schema.
func TestQueueAndCounterTablesMatchTheirLibraries(t *testing.T) {
	counters, err := resil.NewSQLCounterStore(new(sql.DB), "rate_limits")
	if err != nil {
		t.Fatal(err)
	}
	ours := strings.Join(strings.Fields(schemaSQL(t)), " ")
	for _, stmt := range slices.Concat(hail.Schema("webhooks"), hail.Schema("text_messages"), []string{counters.Schema()}) {
		if want := strings.Join(strings.Fields(stmt), " ") + ";"; !strings.Contains(ours, want) {
			t.Errorf("missing %s", want)
		}
	}
}
