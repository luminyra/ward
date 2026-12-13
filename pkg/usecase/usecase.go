// Package usecase defines the shape of application-layer handlers. It
// depends only on the standard library, so it can move to its own module
// unchanged. Calls are logged where they enter ward, by the RPC
// middleware, not here.
package usecase

import "context"

// Command changes state.
type Command[C any] interface {
	Handle(ctx context.Context, cmd C) error
}

// CommandWithResult changes state and returns what the caller needs at
// once, such as the record it created or the tokens of a new session.
type CommandWithResult[C, R any] interface {
	Handle(ctx context.Context, cmd C) (R, error)
}

// Query reads state without changing it.
type Query[Q, R any] interface {
	Handle(ctx context.Context, q Q) (R, error)
}
