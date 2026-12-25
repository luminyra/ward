package ward

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net"
	"time"

	"github.com/jackc/pgx/v5"
	discovery "github.com/luminyra/disc/consul"
	"github.com/luminyra/dove/nats"
	"github.com/luminyra/ioc"
	"github.com/luminyra/veto"
	natsgo "github.com/nats-io/nats.go"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
)

// Check reports what would stop ward from starting with cfg, or leave it
// without a server it needs, that loading the configuration does not see:
// signing keys that cannot be read, a certificate that is missing or not
// ward's, addresses that cannot be listened on. It builds the service as a
// start does, and runs none of it: it opens no listener, contacts neither the
// database nor any other server, and changes nothing. No error holds a
// secret's value.
func Check(ctx context.Context, cfg Config) error {
	logger := slog.New(slog.DiscardHandler)
	_, _, discoveryErr := join(cfg, logger)
	_, identityErr := identity(cfg, logger)
	return errors.Join(
		checkDatabase(cfg.Database.URL),
		checkListeners(ctx, cfg),
		cfg.NATS.checkConnection(),
		checkCollector(cfg.Telemetry.Endpoint),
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

// checkDatabase parses the URL, which the driver does only when it connects.
// Its error may quote part of a password, so only a file it could not read,
// such as sslrootcert, is named.
func checkDatabase(url string) error {
	_, err := pgx.ParseConfig(url)
	if err == nil {
		return nil
	}
	if file, ok := errors.AsType[*fs.PathError](err); ok {
		return fmt.Errorf("database.url: %w", file)
	}
	return veto.Field("database.url", url, func(string) error {
		return veto.Fail("INVALID_URL", "must be a PostgreSQL URL, such as postgres://ward@db:5432/ward")
	})
}

// checkListeners reports the addresses that cannot be listened on, whatever
// else runs on the machine.
func checkListeners(ctx context.Context, cfg Config) error {
	type listener struct{ key, addr string }
	listeners := []listener{{"grpc.addr", cfg.GRPC.Addr}, {"http.addr", cfg.HTTP.Addr}}
	if !cfg.Internal.Disabled {
		listeners = append(listeners, listener{"internal.addr", cfg.Internal.Addr})
	}
	var errs []error
	taken := map[string]string{}
	for _, l := range listeners {
		errs = append(errs, veto.Field(l.key, l.addr, func(addr string) error {
			if addr == "" { // a free port
				return nil
			}
			_, service, err := net.SplitHostPort(addr)
			if err != nil {
				return veto.Fail("ADDRESS", "must be host:port, or :port for every address")
			}
			port, err := net.DefaultResolver.LookupPort(ctx, "tcp", service)
			if err != nil {
				return veto.Fail("ADDRESS", "must have a port from 0 to 65535")
			}
			if other, ok := taken[addr]; ok && port != 0 {
				return veto.Fail("ADDRESS_TAKEN", "is that of "+other+" too")
			}
			taken[addr] = l.key
			return nil
		}))
	}
	return errors.Join(errs...)
}

// errOffline is what offline answers a client that dials.
var errOffline = errors.New("offline")

// offline stands in for the NATS server, so that the client reads its URL as
// it does at startup and dials nothing.
type offline struct{}

func (offline) InProcessConn() (net.Conn, error) { return nil, errOffline }

// checkConnection reads the URL and the credentials file as the client does.
// With a file it cannot use, ward starts and never connects.
func (c NATSConfig) checkConnection() error {
	if c.URL == "" {
		return nil
	}
	conn, err := nats.Connect(nats.Connection{URL: c.URL}, nats.ConnectOptions{
		Logger: slog.New(slog.DiscardHandler), Options: []natsgo.Option{natsgo.InProcessServer(offline{})},
	})
	if err == nil {
		conn.Close()
	}
	var errs []error
	if err != nil && !errors.Is(err, errOffline) {
		// The error may quote the URL, and with it a password.
		errs = append(errs, veto.Field("nats.url", c.URL, func(string) error {
			return veto.Fail("INVALID_URL", "must be a URL such as nats://nats:4222, or several separated by commas")
		}))
	}
	if c.CredsFile != "" {
		if err := readCredentials(c.CredsFile); err != nil {
			errs = append(errs, fmt.Errorf("nats.creds_file: %w", err))
		}
	}
	return errors.Join(errs...)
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

// checkCollector parses the endpoint as the exporters do. The client
// connects only when it is first used.
func checkCollector(endpoint string) error {
	if endpoint == "" {
		return nil
	}
	conn, err := grpc.NewClient(endpoint, grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		return fmt.Errorf("telemetry.otlp_endpoint: %w", err)
	}
	return conn.Close()
}
