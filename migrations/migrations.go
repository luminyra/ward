// Package migrations exposes the embedded ward schema.
package migrations

import "embed"

// Files contains the migration scripts in version order.
//
//go:embed *.sql
var Files embed.FS
