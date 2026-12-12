package bootstrap

import (
	"log/slog"
	"net/http"
	"time"

	"github.com/luminyra/ioc"
	"github.com/luminyra/seal"
	"github.com/luminyra/srv"
	"github.com/luminyra/ward/internal/adapter/ratelimit"
	appbus "github.com/luminyra/ward/internal/application/app"
	sessionbus "github.com/luminyra/ward/internal/application/session"
	userbus "github.com/luminyra/ward/internal/application/user"
	"github.com/luminyra/ward/internal/infrastructure/transport"
	"github.com/luminyra/ward/internal/port/gateway"
	"github.com/luminyra/ward/internal/port/rpc"
)

// Rate limits for end-user calls. Each instance keeps its own, for up to
// limitKeys keys per limit.
var (
	clientIPLimit = ratelimit.Policy{Rate: 60, Per: time.Minute, Burst: 30}
	loginLimit    = ratelimit.Policy{Rate: 10, Per: time.Hour, Burst: 10}
	mailLimit     = ratelimit.Policy{Rate: 5, Per: time.Hour, Burst: 3}
)

const limitKeys = 100_000

func registerServer(c *ioc.Container) {
	c.Provide(func(c *ioc.Container) (*rpc.Auth, error) {
		d := &deps{c: c}
		cfg := need[Config](d)
		apps := need[appbus.QueryBus](d)
		if d.err != nil {
			return nil, d.err
		}
		return rpc.NewAuth(apps, cfg.AdminToken), nil
	})
	c.Provide(func(*ioc.Container) (rpc.Limits, error) {
		clientIP, err := ratelimit.New(clientIPLimit, limitKeys)
		if err != nil {
			return rpc.Limits{}, err
		}
		login, err := ratelimit.New(loginLimit, limitKeys)
		if err != nil {
			return rpc.Limits{}, err
		}
		mail, err := ratelimit.New(mailLimit, limitKeys)
		if err != nil {
			return rpc.Limits{}, err
		}
		return rpc.Limits{ClientIP: clientIP, Login: login, Mail: mail}, nil
	})
	c.Provide(func(c *ioc.Container) (rpc.Servers, error) {
		d := &deps{c: c}
		users := need[userbus.CommandBus](d)
		sessions := need[sessionbus.CommandBus](d)
		appCommands := need[appbus.CommandBus](d)
		appQueries := need[appbus.QueryBus](d)
		limits := need[rpc.Limits](d)
		if d.err != nil {
			return rpc.Servers{}, d.err
		}
		return rpc.Servers{
			Registration:      rpc.NewRegistrationServer(users, limits),
			EmailVerification: rpc.NewEmailVerificationServer(users, limits),
			PasswordReset:     rpc.NewPasswordResetServer(users, limits),
			Session:           rpc.NewSessionServer(sessions, limits),
			AppAdmin:          rpc.NewAppAdminServer(appCommands, appQueries),
		}, nil
	})
	c.Provide(func(c *ioc.Container) (*transport.Server, error) {
		d := &deps{c: c}
		cfg := need[Config](d)
		logger := need[*slog.Logger](d)
		lifecycle := need[*srv.App](d)
		auth := need[*rpc.Auth](d)
		limits := need[rpc.Limits](d)
		apps := need[appbus.QueryBus](d)
		keys := need[*seal.KeyRing](d)
		servers := need[rpc.Servers](d)
		if d.err != nil {
			return nil, d.err
		}
		cors := gateway.CORS(apps.CheckOrigin, logger)
		clientIP := gateway.ClientIP(cfg.trustedProxies())
		server := transport.New(transport.Config{GRPCAddr: cfg.GRPCAddr, HTTPAddr: cfg.HTTPAddr}, transport.Options{
			Middleware:     append(auth.Middleware(), limits.Middleware()),
			ForwardHeaders: []string{rpc.AppHeader, rpc.ClientIPHeader, rpc.PeerHeader},
			WrapGateway: func(h http.Handler) http.Handler {
				return clientIP(cors(gateway.SessionCookies(h)))
			},
			Ready:    lifecycle.ReadyHandler(),
			Handlers: map[string]http.Handler{"GET /.well-known/jwks.json": keys.Handler(5 * time.Minute)},
		}, logger)
		if err := rpc.RegisterServices(server.Gateway, servers); err != nil {
			return nil, err
		}
		return server, nil
	})
}
