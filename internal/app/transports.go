package app

import (
	"errors"
	"log/slog"
	"net/http"
	"time"

	"github.com/luminyra/obs/telemetry"
	"github.com/luminyra/resil"
	"github.com/luminyra/seal"
	"github.com/luminyra/srv"
	"github.com/luminyra/trans/rest"
	"github.com/luminyra/trans/rpc"
	"github.com/luminyra/trans/rpc/mw"
	wardv1 "github.com/luminyra/ward/api/ward/v1"
	"github.com/luminyra/ward/internal/admin"
	"github.com/luminyra/ward/internal/auth"
	"github.com/luminyra/ward/internal/config"
	"github.com/luminyra/ward/internal/oauth"
	"google.golang.org/grpc/stats"
)

type transports struct {
	grpc    *rpc.Endpoint
	gateway *rest.Gateway
	http    *srv.HTTPServer
}

func newTransports(
	app *srv.App, cfg config.Config, id *identity, authService *auth.Service, adminServices admin.Services,
	limiter *resil.Limiter, instruments *telemetry.Instruments, logger *slog.Logger,
) (*transports, error) {
	unary, streams := mw.ServerChain(
		mw.Recover(logger), mw.Propagate(), mw.Authenticate(id.authenticate), mw.Authorize(seal.RequireScopes), mw.Server{Unary: id.tenant},
	)
	endpoint := rpc.NewEndpoint(cfg.GRPCAddr, rpc.Options{
		UnaryInterceptors: unary, StreamInterceptors: streams,
		StatsHandlers: []stats.Handler{instruments.GRPCServerHandler()},
	})
	gateway := rest.Mount(endpoint, rest.Options{})
	err := errors.Join(
		wardv1.RegisterAuthServiceTrans(gateway, authService),
		wardv1.RegisterMeServiceTrans(gateway, auth.NewMe(authService)),
		wardv1.RegisterTenantServiceTrans(gateway, adminServices.Tenants),
		wardv1.RegisterUserServiceTrans(gateway, adminServices.Users),
		wardv1.RegisterRoleServiceTrans(gateway, adminServices.Roles),
		wardv1.RegisterServiceAccountServiceTrans(gateway, adminServices.ServiceAccounts),
		wardv1.RegisterSessionServiceTrans(gateway, adminServices.Sessions),
		wardv1.RegisterAuditServiceTrans(gateway, adminServices.Audit),
	)
	if err != nil {
		_ = endpoint.Close()
		return nil, errors.New("ward: cannot register service transports")
	}

	mux := http.NewServeMux()
	mux.Handle("GET /livez", srv.LiveHandler())
	mux.Handle("GET /readyz", app.ReadyHandler())
	oauth.Mount(mux, cfg.Issuer, limiter, authService.ClientCredentials, http.HandlerFunc(id.serveJWKS), logger)
	mux.Handle("/", gateway)
	server := &http.Server{Handler: instruments.HTTP(accessLog(logger, mux)), ReadHeaderTimeout: 5 * time.Second}
	return &transports{grpc: endpoint, gateway: gateway, http: srv.HTTP(cfg.HTTPAddr, server)}, nil
}
