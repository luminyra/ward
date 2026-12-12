package bootstrap

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"time"

	"github.com/luminyra/cask"
	"github.com/luminyra/dove/outbox"
	"github.com/luminyra/ioc"
	"github.com/luminyra/srv"
	"github.com/luminyra/tick"
	"github.com/luminyra/ward/internal/adapter/persistence"
	"github.com/luminyra/ward/internal/infrastructure/database"
	"github.com/luminyra/ward/internal/infrastructure/transport"
	"github.com/luminyra/ward/internal/pkg/clock"
)

// Service is the assembled ward process. srv runs it: migrations first,
// then the mail relay, housekeeping and the transports, with readiness
// tied to the database. The container closes the resources after Run
// returns.
type Service struct {
	lifecycle *srv.App
	server    *transport.Server
}

// Run serves until ctx ends, then shuts down gracefully.
func (s *Service) Run(ctx context.Context) error { return s.lifecycle.Run(ctx) }

// GRPCAddr returns the bound gRPC address once the service has started.
func (s *Service) GRPCAddr() net.Addr { return s.server.GRPCAddr() }

// HTTPAddr returns the bound HTTP address once the service has started.
func (s *Service) HTTPAddr() net.Addr { return s.server.HTTPAddr() }

func registerLifecycle(c *ioc.Container) {
	// Housekeeping deletes expired sessions and one-time tokens hourly.
	c.Provide(func(c *ioc.Container) (*tick.Scheduler, error) {
		d := &deps{c: c}
		sessions := need[*persistence.SessionRepository](d)
		tokens := need[*persistence.UserTokenRepository](d)
		clk := need[clock.Clock](d)
		logger := need[*slog.Logger](d)
		if d.err != nil {
			return nil, d.err
		}
		s := &tick.Scheduler{Logger: logger}
		s.Add(tick.Job{
			Name: "delete-expired", Schedule: tick.Every(time.Hour), Timeout: time.Minute,
			Run: func(ctx context.Context) error {
				_, sessionErr := sessions.DeleteExpired(ctx, clk.Now())
				_, tokenErr := tokens.DeleteExpired(ctx, clk.Now())
				return errors.Join(sessionErr, tokenErr)
			},
		})
		return s, nil
	})
	c.Provide(func(c *ioc.Container) (*Service, error) {
		d := &deps{c: c}
		db := need[*cask.DB](d)
		lifecycle := need[*srv.App](d)
		relay := need[*outbox.Relay](d)
		housekeeping := need[*tick.Scheduler](d)
		server := need[*transport.Server](d)
		if d.err != nil {
			return nil, d.err
		}
		lifecycle.Check("postgres", db.Ping)
		lifecycle.Add(srv.Hook("migrations", func(ctx context.Context) error { return database.Migrate(ctx, db) }, nil))
		lifecycle.Add(srv.Serve("mail-relay", relay), srv.Serve("housekeeping", housekeeping))
		lifecycle.Add(server.Components()...)
		return &Service{lifecycle: lifecycle, server: server}, nil
	})
}
