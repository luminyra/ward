package persistence

import (
	"context"

	"github.com/luminyra/cask"
)

// Transactor runs use cases in one database transaction. Repositories and
// the outbox join the transaction through the context.
type Transactor struct{ db *cask.DB }

func NewTransactor(db *cask.DB) *Transactor { return &Transactor{db: db} }

// InTx commits when fn succeeds and rolls back when it fails. Nested calls
// join the outer transaction.
func (t *Transactor) InTx(ctx context.Context, fn func(ctx context.Context) error) error {
	return t.db.Tx(ctx, fn)
}
