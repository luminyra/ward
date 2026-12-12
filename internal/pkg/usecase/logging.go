package usecase

import (
	"context"
	"log/slog"
	"time"
)

// LogCommand logs every call of handler under operation, such as
// "user.register", with its duration and error. It never logs the command,
// which can hold passwords and tokens.
func LogCommand[C, R any](operation string, handler Command[C, R], logger *slog.Logger) Command[C, R] {
	return logged[C, R]{kind: "command", operation: operation, handle: handler.Handle, logger: logger}
}

// LogQuery is LogCommand for queries.
func LogQuery[Q, R any](operation string, handler Query[Q, R], logger *slog.Logger) Query[Q, R] {
	return logged[Q, R]{kind: "query", operation: operation, handle: handler.Handle, logger: logger}
}

type logged[I, R any] struct {
	kind      string
	operation string
	handle    func(context.Context, I) (R, error)
	logger    *slog.Logger
}

func (l logged[I, R]) Handle(ctx context.Context, in I) (R, error) {
	start := time.Now()
	result, err := l.handle(ctx, in)
	attrs := []any{slog.String(l.kind, l.operation), slog.Duration("duration", time.Since(start))}
	if err != nil {
		l.logger.InfoContext(ctx, "use case failed", append(attrs, slog.Any("error", err))...)
	} else {
		l.logger.DebugContext(ctx, "use case succeeded", attrs...)
	}
	return result, err
}
