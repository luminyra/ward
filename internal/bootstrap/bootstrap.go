// Package bootstrap assembles ward in an ioc container. It is the only
// package that knows every layer; the layers know nothing of ioc.
package bootstrap

import (
	"log/slog"

	"github.com/luminyra/ioc"
	"github.com/luminyra/ward/internal/pkg/clock"
)

// Register adds every part of ward to c. Nothing is built until a Resolve,
// usually of *Service.
func Register(c *ioc.Container, cfg Config, logger *slog.Logger) {
	c.Supply(cfg)
	c.Supply(logger)
	c.Supply[clock.Clock](clock.System{})
	registerInfrastructure(c)
	registerMail(c)
	registerUser(c)
	registerSession(c)
	registerApp(c)
	registerServer(c)
	registerLifecycle(c)
}

// deps resolves a provider's dependencies and keeps the first error, so the
// provider checks once after asking for everything it needs.
type deps struct {
	c   *ioc.Container
	err error
}

// need resolves T, or returns its zero value once a resolution has failed.
func need[T any](d *deps) T {
	var v T
	if d.err == nil {
		v, d.err = d.c.Resolve[T]()
	}
	return v
}
