package ward

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net"
	"net/netip"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/luminyra/cask"
	discovery "github.com/luminyra/disc/consul"
	"github.com/luminyra/dove/nats"
	"github.com/luminyra/ioc"
	"github.com/luminyra/veto"
	natsgo "github.com/nats-io/nats.go"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/resolver"
)

// Check reports what would stop ward from starting with cfg, or leave it
// without a server it needs, that loading the configuration does not see:
// signing keys that cannot be read, a certificate that is missing or not
// ward's, addresses that cannot be listened on. It builds the service as a
// start does, and runs none of it: it opens no listener, looks up no name,
// contacts neither the database nor any other server, and changes nothing.
// Its errors name settings and files, and leave out the values of settings
// that may hold a secret.
func Check(ctx context.Context, cfg Config) error {
	logger := slog.New(slog.DiscardHandler)
	_, _, discoveryErr := join(cfg, logger)
	_, identityErr := identity(cfg, logger)
	return errors.Join(
		checkDatabase(cfg.Database),
		checkListeners(ctx, cfg),
		cfg.NATS.checkCredentials(),
		discoveryErr,
		identityErr,
		assemble(ctx, cfg, logger),
	)
}

// assemble builds the service and closes it. The parts that would reach out
// as soon as they are built, to NATS, Redis and the collector, are left out;
// Check looks at them, and at those that fail apart, on its own.
func assemble(ctx context.Context, cfg Config, logger *slog.Logger) (err error) {
	cfg.NATS.URL, cfg.Redis.URL, cfg.Telemetry.Endpoint = "", "", ""
	cfg.Database.URL, cfg.Database.Password = "postgres://ward@database/ward", ""
	cfg.Discovery = discovery.ServiceConfig{}
	cfg.Identity.Enabled = false

	c := ioc.New()
	Register(c, cfg, logger)
	defer func() {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		defer cancel()
		err = errors.Join(err, c.Close(ctx))
	}()
	_, err = c.Resolve[*Service]()
	return err
}

// checkDatabase parses the URL, which the driver does only when it connects,
// and adds the password to it as a start does. The driver's error may quote
// part of a password, so only a file it could not read, such as sslrootcert,
// is named.
func checkDatabase(pool cask.PoolConfig) error {
	_, err := pgx.ParseConfig(pool.URL)
	if err == nil {
		if pool.Password == "" {
			return nil
		}
		db, err := cask.PoolConfig{URL: pool.URL, Password: pool.Password}.OpenPool("pgx")
		if err != nil {
			return fmt.Errorf("database.password: %w", err)
		}
		return db.Close()
	}
	if file, ok := errors.AsType[*fs.PathError](err); ok {
		return fmt.Errorf("database.url: %w", file)
	}
	return veto.Field("database.url", pool.URL, func(string) error {
		return veto.Fail("INVALID_URL", "must be a PostgreSQL URL, such as postgres://ward@db:5432/ward")
	})
}

// checkListeners reports the addresses that cannot be listened on, whatever
// else runs on the machine and whichever addresses it has.
func checkListeners(ctx context.Context, cfg Config) error {
	type listener struct{ key, addr string }
	listeners := []listener{{"grpc.addr", cfg.GRPC.Addr}, {"http.addr", cfg.HTTP.Addr}}
	if !cfg.Internal.Disabled {
		listeners = append(listeners, listener{"internal.addr", cfg.Internal.Addr})
	}
	var errs []error
	type bound struct {
		key, host string
		port      int
	}
	var taken []bound
	for _, l := range listeners {
		errs = append(errs, veto.Field(l.key, l.addr, func(addr string) error {
			if addr == "" { // a free port
				return nil
			}
			host, service, err := net.SplitHostPort(addr)
			if err != nil {
				return veto.Fail("ADDRESS", "must be host:port, or :port for every address")
			}
			port, err := net.DefaultResolver.LookupPort(ctx, "tcp", service)
			if err != nil {
				return veto.Fail("ADDRESS", "must have a port from 0 to 65535")
			}
			if port == 0 {
				return nil
			}
			for _, other := range taken {
				if port == other.port && overlap(host, other.host) {
					return veto.Fail("ADDRESS_TAKEN", "has the port of "+other.key+" on the same address")
				}
			}
			taken = append(taken, bound{l.key, host, port})
			return nil
		}))
	}
	return errors.Join(errs...)
}

// overlap reports whether listeners on the hosts a and b, with one port, are
// in each other's way: they are the same, or one of them is every address. A
// name other than localhost is compared as it is written, as only a name
// server could tell its address.
func overlap(a, b string) bool {
	every := func(host string) bool {
		ip, err := netip.ParseAddr(host)
		return host == "" || err == nil && ip.Unmap().IsUnspecified()
	}
	same := func(host string) string {
		if host = strings.ToLower(host); host == "localhost" {
			return "127.0.0.1"
		}
		if ip, err := netip.ParseAddr(host); err == nil {
			return ip.Unmap().String()
		}
		return host
	}
	return every(a) || every(b) || same(a) == same(b)
}

// errOffline is what offline answers a client that dials.
var errOffline = errors.New("offline")

// offline stands in for the NATS server, so that the client reads its URL as
// it does at startup and dials nothing.
type offline struct{}

func (offline) InProcessConn() (net.Conn, error) { return nil, errOffline }

// natsURL accepts what the NATS client can read, and the empty URL. The
// client's error may quote the URL, and with it a password.
func natsURL(url string) error {
	if url == "" {
		return nil
	}
	conn, err := nats.Connect(nats.Connection{URL: url}, nats.ConnectOptions{
		Logger: slog.New(slog.DiscardHandler), Options: []natsgo.Option{natsgo.InProcessServer(offline{})},
	})
	if err == nil {
		conn.Close()
	}
	if err != nil && !errors.Is(err, errOffline) {
		return veto.Fail("INVALID_URL", "must be a URL such as nats://nats:4222, or several separated by commas")
	}
	return nil
}

// checkCredentials reads the credentials file as the client does. With one
// it cannot use, ward starts and never connects.
func (c NATSConfig) checkCredentials() error {
	if c.URL == "" || c.CredsFile == "" {
		return nil
	}
	if err := readCredentials(c.CredsFile); err != nil {
		return fmt.Errorf("nats.creds_file: %w", err)
	}
	return nil
}

// readCredentials gets the token and the key from a NATS credentials file.
func readCredentials(file string) error {
	var o natsgo.Options
	if err := natsgo.UserCredentials(file)(&o); err != nil {
		return err
	}
	if _, err := o.UserJWT(); err != nil {
		return err
	}
	_, err := o.SignatureCB(nil)
	return err
}

// collector accepts the endpoints that the exporters reach: host:port, or a
// gRPC target such as dns:///collector:4317. They take http://collector:4317
// too, and never send anything. The client connects only when it is first
// used. No error quotes the endpoint, which may hold a password by mistake.
func collector(endpoint string) error {
	if endpoint == "" {
		return nil
	}
	invalid := veto.Fail("INVALID_ENDPOINT", "must be the host:port of an OTLP/gRPC collector, such as collector:4317, without http://")
	if strings.Contains(endpoint, "@") {
		return invalid
	}
	if scheme, _, _ := strings.Cut(endpoint, ":"); resolver.Get(scheme) == nil {
		_, port, err := net.SplitHostPort(endpoint)
		if err != nil || strings.ContainsAny(endpoint, "/?#") {
			return invalid
		}
		if _, err := strconv.ParseUint(port, 10, 16); err != nil {
			return invalid
		}
	}
	conn, err := grpc.NewClient(endpoint, grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		return invalid
	}
	return conn.Close()
}
