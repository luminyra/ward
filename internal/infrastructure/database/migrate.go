package database

import (
	"context"
	"embed"
	"io/fs"

	"github.com/luminyra/cask"
)

//go:embed migrations/*.sql
var files embed.FS

// migrations holds the SQL files at its root, as cask expects. fs.Sub fails
// only for an invalid path, and this one is constant.
var migrations, _ = fs.Sub(files, "migrations")

// Migrate applies the embedded migrations that have not run yet.
func Migrate(ctx context.Context, db *cask.DB) error {
	return db.Migrate(ctx, migrations)
}
