package ward

import (
	"context"

	"github.com/luminyra/cask"
	"github.com/luminyra/ioc"
	"github.com/luminyra/ward/internal/adapter/persistence"
	"github.com/luminyra/ward/internal/adapter/persistence/migrations"
	"github.com/luminyra/ward/internal/application/access"
	"github.com/luminyra/ward/internal/application/accounts"
	"github.com/luminyra/ward/internal/application/apps"
	"github.com/luminyra/ward/internal/application/bootstrap"
	"github.com/luminyra/ward/internal/application/usecase"
)

// Bootstrap gives ward an administrator, as bootstrap.Service.Run does, with
// the parts that Register added to c. It migrates the database first, so that
// it works before ward ever ran, and beside a ward that is running.
func Bootstrap(ctx context.Context, c *ioc.Container, r bootstrap.Request) (bootstrap.Result, error) {
	db, err := c.Resolve[*cask.DB]()
	if err != nil {
		return bootstrap.Result{}, err
	}
	if err := db.Migrate(ctx, migrations.FS); err != nil {
		return bootstrap.Result{}, err
	}
	s, err := c.Resolve[*bootstrap.Service]()
	if err != nil {
		return bootstrap.Result{}, err
	}
	return s.Run(ctx, r)
}

func registerBootstrap(c *ioc.Container) {
	c.Provide(func(c *ioc.Container) (*access.Admins, error) {
		cfg, roles := c.Need[Config]().Console, c.Need[*persistence.OrgRepository]()
		id, err := cfg.appID()
		if err != nil {
			return nil, err
		}
		return &access.Admins{Roles: roles, Holders: roles, AppID: id, Holding: cfg.Roles}, nil
	})
	c.Provide(func(c *ioc.Container) (*bootstrap.Service, error) {
		return &bootstrap.Service{
			Apps: c.Need[*apps.Manager](), Accounts: c.Need[*accounts.Operator](), Access: c.Need[*access.Service](),
			Tx: c.Need[*usecase.Unit](), Role: c.Need[Config]().Console.Roles[0],
		}, nil
	})
}
