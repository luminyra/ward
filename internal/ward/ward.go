// Package ward assembles the ward program in an ioc container. It is the
// only package that knows every layer; the layers know nothing of ioc.
//
// The container holds the parts that are shared or have a lifecycle: the
// configuration, logger, telemetry, database, outbox, keys and the use
// cases. Parts that one place alone needs, such as the HTTP server or a
// repository only one bus uses, are built where they are used.
package ward

import (
	"io"
	"log/slog"

	"github.com/luminyra/ioc"
	"github.com/luminyra/obs/telemetry"
	"github.com/luminyra/sl"
	"github.com/luminyra/ward/internal/port/rpc"
	"github.com/luminyra/ward/pkg/clock"
)

// NewLogger returns the logger cfg describes, writing to w. Records logged
// during a call carry its trace and the calling app's ID, and attributes
// named like a secret setting of Config are masked wherever they appear.
func NewLogger(cfg sl.Config, w io.Writer) *slog.Logger {
	return sl.New(w, cfg,
		sl.Middleware(telemetry.LogMiddleware(rpc.LogAttrs)),
		sl.FormatMiddleware(sl.Redact(program.SecretNames[Config]()...)),
	)
}

// Register adds every part of ward to c. Nothing is built until a Resolve,
// usually of *Service.
func Register(c *ioc.Container, cfg Config, logger *slog.Logger) {
	c.Supply(cfg)
	c.Supply(baseLogger{logger})
	// Everything logs through the telemetry's handler, which also sends
	// records to the collector with telemetry.otlp_logs.
	c.Provide(func(c *ioc.Container) (*slog.Logger, error) {
		return slog.New(c.Need[*telemetry.Instruments]().LogHandler(logger.Handler())), nil
	})
	c.Supply[clock.Clock](clock.System{})
	registerAdapters(c)
	registerEvents(c)
	registerUseCases(c)
	registerBootstrap(c)
	registerService(c)
}

// baseLogger is the logger before telemetry wraps it: the telemetry reports
// failed exports to it, so that they are not exported in turn.
type baseLogger struct{ *slog.Logger }
