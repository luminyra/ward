// Package app wires Ward's transport, persistence, and worker components.
package app

import (
	"context"
	"database/sql"
	"encoding/base64"
	"errors"
	"io"
	"log/slog"
	"net"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/luminyra/cask"
	"github.com/luminyra/conf"
	"github.com/luminyra/dove"
	"github.com/luminyra/dove/outbox"
	"github.com/luminyra/ioc"
	"github.com/luminyra/obs/telemetry"
	"github.com/luminyra/resil"
	"github.com/luminyra/srv"
	"github.com/luminyra/ward/internal/admin"
	"github.com/luminyra/ward/internal/audit"
	"github.com/luminyra/ward/internal/auth"
	"github.com/luminyra/ward/internal/config"
	"github.com/luminyra/ward/internal/keys"
	"github.com/luminyra/ward/internal/secret"
	"github.com/luminyra/ward/internal/store"
	"github.com/luminyra/ward/migrations"
)

// Bootstrap initializes the platform tenant and its administrator before any
// listener starts. Ward uses the same startup hook in the process and tests.
type Bootstrap func(context.Context, *store.Store, *secret.Passwords) error

// Process is a single-use Ward service with shared configuration and lifecycle.
type Process struct {
	app        *srv.App
	transports *transports
}

// New constructs the service. The caller owns the audit publisher and closes
// it after Run returns.
func New(cfg config.Config, bootstrap Bootstrap, publisher dove.Publisher, output io.Writer, clock func() time.Time) (*Process, error) {
	if cfg.Validate() != nil || bootstrap == nil || publisher == nil || output == nil {
		return nil, errors.New("ward: invalid service configuration")
	}
	if clock == nil {
		clock = time.Now
	}
	logger := newLogger(output)
	instruments := telemetry.New()
	container := ioc.New()
	provideResources(container, cfg, clock, instruments)
	process, err := assemble(container, cfg, bootstrap, publisher, logger, instruments, clock)
	if err != nil {
		_ = container.Close(context.Background())
		return nil, err
	}
	logger.Info("ward configured", "config", conf.Redact(cfg))
	return process, nil
}

func provideResources(container *ioc.Container, cfg config.Config, clock func() time.Time, instruments *telemetry.Instruments) {
	container.Provide(func(*ioc.Container) (*sql.DB, error) {
		pool, err := sql.Open("pgx", cfg.DatabaseURL)
		if err != nil {
			return nil, errors.New("ward: cannot open the database")
		}
		return pool, nil
	})
	container.Provide(func(c *ioc.Container) (*store.Store, error) {
		pool, err := c.Resolve[*sql.DB]()
		if err != nil {
			return nil, err
		}
		db, err := cask.New(pool, cask.Config{Dialect: cask.Postgres, Now: clock, Hook: instruments.CaskHook()})
		if err != nil {
			return nil, errors.New("ward: cannot configure the database")
		}
		return store.New(db), nil
	})
	container.Provide(func(c *ioc.Container) (*outbox.Outbox, error) {
		pool, err := c.Resolve[*sql.DB]()
		if err != nil {
			return nil, err
		}
		box, err := outbox.New(pool, outbox.Config{Dialect: outbox.Postgres})
		if err != nil {
			return nil, errors.New("ward: cannot configure the audit outbox")
		}
		return box, nil
	})
}

func assemble(
	container *ioc.Container, cfg config.Config, bootstrap Bootstrap, publisher dove.Publisher,
	logger *slog.Logger, instruments *telemetry.Instruments, clock func() time.Time,
) (*Process, error) {
	st, err := container.Resolve[*store.Store]()
	if err != nil {
		return nil, err
	}
	box, err := container.Resolve[*outbox.Outbox]()
	if err != nil {
		return nil, err
	}
	manager, err := signingKeys(st, cfg, clock)
	if err != nil {
		return nil, err
	}
	limiter, err := resil.NewLimiter(resil.LimiterConfig{Rate: cfg.AuthRate, Burst: cfg.AuthBurst})
	if err != nil {
		return nil, errors.New("ward: cannot configure authentication rate limit")
	}
	passwords := secret.NewPasswords()
	recorder := audit.New(st, box)
	id := new(identity)
	authService := auth.New(st, passwords, limiter, cfg, clock, id.sign, recorder.Record)
	adminServices := admin.New(st, passwords, clock, recorder.Record)

	app := srv.New(srv.Config{Logger: logger})
	network, err := newTransports(app, cfg, id, authService, adminServices, limiter, instruments, logger)
	if err != nil {
		return nil, err
	}
	relay := box.Relay(instruments.DovePublisher(publisher), outbox.RelayConfig{Logger: logger})
	cluster, local := manager.Schedulers(logger, cfg.LockoutWindow, cfg.AuditRetention, func(ctx context.Context, _ string) error {
		return recorder.Record(ctx, store.AuditEvent{ActorKind: "system", Action: "key.rotated", TargetKind: "signing_key", Outcome: "success"})
	})
	app.Check("postgres", func(ctx context.Context) error {
		if err := st.DB.Pool().PingContext(ctx); err != nil {
			return errors.New("ward: PostgreSQL is unavailable")
		}
		return nil
	})
	app.Check("signing-identity", func(context.Context) error {
		if id.current.Load() == nil {
			return errIdentityUnavailable
		}
		return nil
	})
	app.Add(
		srv.Cleanup("ioc", container.Close),
		srv.Hook("migrations", func(ctx context.Context) error {
			if err := st.DB.Migrate(ctx, migrations.Files); err != nil {
				return errors.New("ward: database migration failed")
			}
			return nil
		}, nil),
		srv.Hook("platform-tenant", func(ctx context.Context) error {
			if err := bootstrap(ctx, st, passwords); err != nil {
				return errors.New("ward: platform tenant initialization failed")
			}
			return nil
		}, nil),
		srv.Hook("signing-keys", func(ctx context.Context) error {
			if err := manager.Bootstrap(ctx); err != nil {
				return errors.New("ward: signing key initialization failed")
			}
			tenant, err := st.TenantBySlug(ctx, "platform")
			if err != nil {
				return errors.New("ward: platform tenant is unavailable")
			}
			return id.initialize(cfg, manager.Ring(), tenant.ID.String(), clock)
		}, nil),
		srv.Serve("grpc", network.grpc),
		srv.Together(srv.Drain("gateway", network.gateway), srv.Serve("http", network.http)),
		srv.Worker("audit-relay", relayWorker(relay)),
		srv.Worker("cluster-tasks", cluster.Run),
		srv.Worker("local-tasks", local.Run),
	)
	return &Process{app: app, transports: network}, nil
}

func signingKeys(st *store.Store, cfg config.Config, clock func() time.Time) (*keys.Manager, error) {
	current, currentErr := base64.StdEncoding.Strict().DecodeString(cfg.KEK)
	previous, previousErr := base64.StdEncoding.Strict().DecodeString(cfg.KEKPrevious)
	defer clear(current)
	defer clear(previous)
	if currentErr != nil || previousErr != nil {
		return nil, errors.New("ward: cannot decode signing-key encryption configuration")
	}
	cipher, err := secret.NewKeyCipher(current, previous)
	if err != nil {
		return nil, errors.New("ward: cannot configure signing-key encryption")
	}
	return keys.New(st, cipher, cfg.SigningAlg, clock), nil
}

func relayWorker(relay *outbox.Relay) func(context.Context) error {
	return func(ctx context.Context) error {
		if err := relay.Start(ctx); err != nil {
			return err
		}
		stop := context.AfterFunc(ctx, func() { _ = relay.Close() })
		defer stop()
		return relay.Wait()
	}
}

func (p *Process) Run(ctx context.Context) error { return p.app.Run(ctx) }
func (p *Process) HTTPAddr() net.Addr            { return p.transports.http.Addr() }
func (p *Process) GRPCAddr() net.Addr            { return p.transports.grpc.Addr() }
