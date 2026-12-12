package bootstrap

import (
	"log/slog"

	"github.com/luminyra/cask"
	"github.com/luminyra/ioc"
	"github.com/luminyra/ward/internal/adapter/persistence"
	appbus "github.com/luminyra/ward/internal/application/app"
	"github.com/luminyra/ward/internal/application/app/command"
	"github.com/luminyra/ward/internal/application/app/query"
	"github.com/luminyra/ward/internal/pkg/clock"
	"github.com/luminyra/ward/internal/pkg/usecase"
)

func registerApp(c *ioc.Container) {
	c.Provide(func(c *ioc.Container) (*persistence.AppRepository, error) {
		d := &deps{c: c}
		db := need[*cask.DB](d)
		if d.err != nil {
			return nil, d.err
		}
		return persistence.NewAppRepository(db), nil
	})
	c.Provide(func(c *ioc.Container) (*persistence.SecretKeyRepository, error) {
		d := &deps{c: c}
		db := need[*cask.DB](d)
		if d.err != nil {
			return nil, d.err
		}
		return persistence.NewSecretKeyRepository(db), nil
	})
	c.Provide(func(c *ioc.Container) (*persistence.AppReadModel, error) {
		d := &deps{c: c}
		db := need[*cask.DB](d)
		if d.err != nil {
			return nil, d.err
		}
		return persistence.NewAppReadModel(db), nil
	})
	c.Provide(func(c *ioc.Container) (appbus.CommandBus, error) {
		d := &deps{c: c}
		apps := need[*persistence.AppRepository](d)
		keys := need[*persistence.SecretKeyRepository](d)
		clk := need[clock.Clock](d)
		logger := need[*slog.Logger](d)
		if d.err != nil {
			return appbus.CommandBus{}, d.err
		}
		return appbus.CommandBus{
			CreateApp:         usecase.LogCommand("app.create_app", command.NewCreateAppHandler(apps, clk), logger),
			SetAllowedOrigins: usecase.LogCommand("app.set_allowed_origins", command.NewSetAllowedOriginsHandler(apps), logger),
			SetEmailLinks:     usecase.LogCommand("app.set_email_links", command.NewSetEmailLinksHandler(apps), logger),
			CreateSecretKey:   usecase.LogCommand("app.create_secret_key", command.NewCreateSecretKeyHandler(apps, keys, clk), logger),
			RevokeSecretKey:   usecase.LogCommand("app.revoke_secret_key", command.NewRevokeSecretKeyHandler(apps, keys, clk), logger),
		}, nil
	})
	c.Provide(func(c *ioc.Container) (appbus.QueryBus, error) {
		d := &deps{c: c}
		apps := need[*persistence.AppReadModel](d)
		logger := need[*slog.Logger](d)
		if d.err != nil {
			return appbus.QueryBus{}, d.err
		}
		return appbus.QueryBus{
			GetApp:                usecase.LogQuery("app.get_app", query.NewGetAppHandler(apps), logger),
			ListApps:              usecase.LogQuery("app.list_apps", query.NewListAppsHandler(apps), logger),
			ListSecretKeys:        usecase.LogQuery("app.list_secret_keys", query.NewListSecretKeysHandler(apps), logger),
			AuthenticateSecretKey: usecase.LogQuery("app.authenticate_secret_key", query.NewAuthenticateSecretKeyHandler(apps), logger),
			CheckOrigin:           usecase.LogQuery("app.check_origin", query.NewCheckOriginHandler(apps), logger),
		}, nil
	})
}
