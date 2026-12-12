// Package usecase defines the shape of application-layer handlers and the
// decorators every handler gets. It depends only on the standard library,
// so it can move to its own module unchanged.
package usecase

import "context"

// Command changes state and returns its result.
type Command[C, R any] interface {
	Handle(ctx context.Context, cmd C) (R, error)
}

// Query reads state without changing it.
type Query[Q, R any] interface {
	Handle(ctx context.Context, q Q) (R, error)
}
