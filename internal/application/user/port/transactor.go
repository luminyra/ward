package port

import "context"

// Transactor runs fn in one transaction: everything fn stores, and every
// mail it sends, happens or none of it does.
type Transactor interface {
	InTx(ctx context.Context, fn func(ctx context.Context) error) error
}
