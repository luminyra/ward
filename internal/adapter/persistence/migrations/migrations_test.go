package migrations_test

import (
	"database/sql"
	"io/fs"
	"maps"
	"regexp"
	"slices"
	"strings"
	"testing"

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

// initSQL returns the migration that creates the schema.
func initSQL(t *testing.T) string {
	t.Helper()
	b, err := fs.ReadFile(migrations.FS, "0001_init.sql")
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// The outbox tables are copied from dove, so they must follow its schema
// when dove changes it: update 0001_init.sql with the statements it gives.
func TestOutboxTablesMatchDove(t *testing.T) {
	gotColumns, all := outboxSchema(initSQL(t))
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

// The event outbox is dove's too, under a table of its own.
func TestEventOutboxMatchesDove(t *testing.T) {
	b := initSQL(t)
	box, err := outbox.New(new(sql.DB), outbox.Config{Table: "event_outbox", Dialect: outbox.Postgres})
	if err != nil {
		t.Fatal(err)
	}
	for _, stmt := range box.Schema() {
		if !strings.Contains(b, stmt+";") {
			t.Errorf("missing %s", stmt)
		}
	}
}

// The webhook and text queues and the rate limit counters are hail's and resil's
// tables, written out in 0001_init.sql, which must follow when either library
// changes its schema.
func TestQueueAndCounterTablesMatchTheirLibraries(t *testing.T) {
	counters, err := resil.NewSQLCounterStore(new(sql.DB), "rate_limits")
	if err != nil {
		t.Fatal(err)
	}
	ours := strings.Join(strings.Fields(initSQL(t)), " ")
	for _, stmt := range slices.Concat(hail.Schema("webhooks"), hail.Schema("text_messages"), []string{counters.Schema()}) {
		if want := strings.Join(strings.Fields(stmt), " ") + ";"; !strings.Contains(ours, want) {
			t.Errorf("missing %s", want)
		}
	}
}
