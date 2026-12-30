// Package migrations holds ward's PostgreSQL schema, which cask's
// DB.Migrate applies at startup.
//
// A released migration is frozen: cask records the checksum of the whole file,
// comments included, and refuses to start on a database that applied another
// one. Every change of the schema is a new file with the next number, which
// must work on a full database and beside the previous version of ward.
// 0001_init.sql says otherwise of itself; that was so before v0.29.0, and its
// text cannot be corrected any more. TestReleasedMigrationsAreFrozen pins them.
package migrations

import "embed"

// FS holds the migrations, applied in file name order.
//
//go:embed *.sql
var FS embed.FS
