//go:build integration

package audit

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"testing"
	"time"
	"uuid"

	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/luminyra/cask"
	"github.com/luminyra/dove"
	"github.com/luminyra/dove/outbox"
	"github.com/luminyra/seal"
	"github.com/luminyra/ward/internal/store"
	"github.com/luminyra/ward/migrations"
)

func TestAuditAndOutboxShareTransaction(t *testing.T) {
	dsn := os.Getenv("WARD_TEST_DATABASE_URL")
	if dsn == "" {
		t.Fatal("set WARD_TEST_DATABASE_URL or run make integration")
	}
	pool, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatal("cannot open the integration database")
	}
	defer pool.Close()
	db, err := cask.New(pool, cask.Config{Dialect: cask.Postgres})
	if err != nil || db.Migrate(t.Context(), migrations.Files) != nil {
		t.Fatal("cannot configure or migrate the audit database")
	}
	box, err := outbox.New(pool, outbox.Config{Dialect: outbox.Postgres})
	if err != nil {
		t.Fatal("cannot open the audit outbox")
	}
	s := store.New(db)
	recorder := New(s, box)
	broker := dove.NewMemory()
	defer broker.Close()
	source, err := broker.Subscribe(Topic, "audit-fixture")
	if err != nil {
		t.Fatal("cannot subscribe to audit fixture")
	}
	defer source.Close()
	relay := box.Relay(broker, outbox.RelayConfig{Interval: 25 * time.Millisecond})
	if err := relay.Start(t.Context()); err != nil {
		t.Fatal("cannot start the audit relay")
	}
	defer relay.Close()

	tenant := store.Tenant{ID: uuid.NewV7(), Slug: "audit-" + uuid.NewV7().String()[:12], Name: "Audit", Status: store.Active}
	if err := s.Tenants.Insert(t.Context(), &tenant); err != nil {
		t.Fatal("cannot seed audit tenant")
	}
	actor := uuid.NewV7()
	ctx := seal.WithClaims(t.Context(), &seal.Claims{Subject: actor.String(), Tenant: tenant.ID.String()})
	fixture := store.AuditEvent{
		TenantID: &tenant.ID, ActorKind: "user", ActorID: &actor, Action: "user.created",
		TargetID: &actor, TargetKind: "user", Outcome: "success",
	}
	rollback := errors.New("fixture rollback")
	if err := db.Tx(ctx, func(ctx context.Context) error {
		if err := recorder.Record(ctx, fixture); err != nil {
			return err
		}
		return rollback
	}); !errors.Is(err, rollback) {
		t.Fatal("fixture did not roll back")
	}
	if count, err := s.Audit.Count(ctx, cask.Args{"tenant_id": tenant.ID}); err != nil || count != 0 {
		t.Fatal("audit row survived rollback")
	}
	if count, err := db.Get[int](ctx, "SELECT count(*) FROM dove_outbox"); err != nil || count != 0 {
		t.Fatal("outbox event survived rollback")
	}

	fixture.ActorKind = "invalid"
	if err := db.Tx(ctx, func(ctx context.Context) error { return recorder.Record(ctx, fixture) }); !errors.Is(err, errPersist) {
		t.Fatal("invalid audit transaction did not return a safe persistence error")
	}
	fixture.ActorKind = "user"
	if err := db.Tx(ctx, func(ctx context.Context) error { return recorder.Record(ctx, fixture) }); err != nil {
		t.Fatal("cannot commit audit and outbox event")
	}
	pending, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	deliveries, err := source.Fetch(pending, 1)
	if err != nil || len(deliveries) != 1 {
		t.Fatal("audit event was not relayed")
	}
	msg := deliveries[0].Message()
	id, err := uuid.Parse(msg.ID)
	if err != nil || msg.Key != tenant.ID.String() || msg.Headers["subject"] != actor.String() || msg.Headers["tenant"] != tenant.ID.String() {
		t.Fatal("relayed audit event lost its origin and event ID")
	}
	row, err := s.Audit.Get(ctx, id)
	if err != nil || row.Action != fixture.Action || row.TenantID == nil || *row.TenantID != tenant.ID {
		t.Fatal("relayed audit event did not correspond to the persisted audit row")
	}
}
