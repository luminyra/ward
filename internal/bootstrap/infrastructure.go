package bootstrap

import (
	"database/sql"
	"log/slog"

	"github.com/luminyra/cask"
	"github.com/luminyra/ioc"
	"github.com/luminyra/srv"
	"github.com/luminyra/ward/internal/adapter/persistence"
	"github.com/luminyra/ward/internal/infrastructure/database"
)

func registerInfrastructure(c *ioc.Container) {
	// The pool is an io.Closer, so the container closes it on shutdown.
	c.Provide(func(c *ioc.Container) (*sql.DB, error) {
		d := &deps{c: c}
		cfg := need[Config](d)
		if d.err != nil {
			return nil, d.err
		}
		return database.OpenPool(cfg.DatabaseURL)
	})
	c.Provide(func(c *ioc.Container) (*cask.DB, error) {
		d := &deps{c: c}
		pool := need[*sql.DB](d)
		if d.err != nil {
			return nil, d.err
		}
		return database.New(pool)
	})
	c.Provide(func(c *ioc.Container) (*persistence.Transactor, error) {
		d := &deps{c: c}
		db := need[*cask.DB](d)
		if d.err != nil {
			return nil, d.err
		}
		return persistence.NewTransactor(db), nil
	})
	c.Provide(func(c *ioc.Container) (*srv.App, error) {
		d := &deps{c: c}
		logger := need[*slog.Logger](d)
		if d.err != nil {
			return nil, d.err
		}
		return srv.New(srv.Config{Logger: logger}), nil
	})
}
