// Package transport serves the RPC services natively over gRPC and as
// HTTP/JSON through the trans gateway, next to the health endpoints. It knows
// nothing about ward's services: callers supply middleware and register
// services on Gateway.
package transport

import (
	"log/slog"
	"net"
	"net/http"
	"time"

	"github.com/luminyra/srv"
	"github.com/luminyra/trans/rest"
	"github.com/luminyra/trans/rpc"
	"github.com/luminyra/trans/rpc/mw"
)

// Config sets the listen addresses.
type Config struct {
	GRPCAddr string
	HTTPAddr string
}

// Options customize the transports.
type Options struct {
	// Middleware runs after panic recovery and before request validation.
	Middleware []mw.Server
	// ForwardHeaders lists request headers the gateway passes to RPCs as
	// metadata, besides Authorization and trace context.
	ForwardHeaders []string
	// WrapGateway wraps the HTTP gateway, for example with a cross-origin
	// policy. The gateway's own cross-origin check is off, so the wrapper
	// must enforce one.
	WrapGateway func(http.Handler) http.Handler
	// Ready answers GET /readyz.
	Ready http.Handler
	// Handlers serves more routes beside the gateway, keyed by ServeMux
	// pattern, such as "GET /.well-known/jwks.json".
	Handlers map[string]http.Handler
}

// Server holds the transports. Register services on Gateway.
type Server struct {
	Gateway *rest.Gateway
	grpc    *rpc.Endpoint
	http    *srv.HTTPServer
}

// New builds the transports without listening.
func New(cfg Config, opts Options, logger *slog.Logger) *Server {
	unary, streams := mw.ServerChain(append([]mw.Server{mw.Recover(logger)}, opts.Middleware...)...)
	endpoint := rpc.NewEndpoint(cfg.GRPCAddr, rpc.Options{UnaryInterceptors: unary, StreamInterceptors: streams})
	gateway := rest.Mount(endpoint, rest.Options{ForwardHeaders: opts.ForwardHeaders, AllowCrossOrigin: true})
	mux := http.NewServeMux()
	mux.Handle("GET /livez", srv.LiveHandler())
	mux.Handle("GET /readyz", opts.Ready)
	for pattern, h := range opts.Handlers {
		mux.Handle(pattern, h)
	}
	mux.Handle("/", opts.WrapGateway(gateway))
	httpServer := &http.Server{Handler: mux, ReadHeaderTimeout: 5 * time.Second}
	return &Server{Gateway: gateway, grpc: endpoint, http: srv.HTTP(cfg.HTTPAddr, httpServer)}
}

// Components returns the lifecycle components that serve the transports.
// The gateway drains before the HTTP listener closes.
func (s *Server) Components() []srv.Component {
	return []srv.Component{
		srv.Serve("grpc", s.grpc),
		srv.Together(srv.Drain("gateway", s.Gateway), srv.Serve("http", s.http)),
	}
}

// GRPCAddr returns the bound gRPC address once the server has started.
func (s *Server) GRPCAddr() net.Addr { return s.grpc.Addr() }

// HTTPAddr returns the bound HTTP address once the server has started.
func (s *Server) HTTPAddr() net.Addr { return s.http.Addr() }
