package migrations

import (
	"strings"
	"testing"

	"github.com/luminyra/cask"
	"github.com/luminyra/dove/outbox"
)

func TestEmbeddedSchema(t *testing.T) {
	scripts, err := cask.Migrations(Files)
	if err != nil || len(scripts) != 1 || scripts[0].Version != 1 || scripts[0].NoTx {
		t.Fatal("expected one transactional schema migration")
	}
	data, err := Files.ReadFile("0001_init.sql")
	if err != nil {
		t.Fatal("initial migration is not embedded")
	}
	if !strings.HasSuffix(strings.TrimSpace(string(data)), outbox.Schema(outbox.Postgres)) {
		t.Fatal("embedded outbox schema differs from the released library")
	}
}
