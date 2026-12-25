//go:build integration

package ward

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"maps"
	"slices"
	"sync"
	"testing"
	"time"
	"uuid"

	"github.com/luminyra/cask/casktest"
	"github.com/luminyra/dove"
	"github.com/luminyra/dove/outbox"
	"github.com/luminyra/ward/event"
	"github.com/luminyra/ward/internal/adapter/changes"
	"github.com/luminyra/ward/internal/adapter/persistence"
	"github.com/luminyra/ward/internal/adapter/persistence/migrations"
	"github.com/luminyra/ward/internal/adapter/webhook"
	"github.com/luminyra/ward/internal/application/machines"
	"github.com/luminyra/ward/internal/application/usecase"
	"github.com/luminyra/ward/internal/domain/app"
	"github.com/luminyra/ward/internal/domain/machine"
	"github.com/luminyra/ward/pkg/clock"
	"github.com/luminyra/writ"
)

// relayed keeps what an outbox relay publishes.
type relayed struct {
	mu   sync.Mutex
	msgs []dove.Message
}

func (r *relayed) Publish(_ context.Context, msgs ...dove.Message) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.msgs = append(r.msgs, msgs...)
	return nil
}

func (r *relayed) wait(t *testing.T, n int) []dove.Message {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		r.mu.Lock()
		got := slices.Clone(r.msgs)
		r.mu.Unlock()
		if len(got) >= n || time.Now().After(deadline) {
			return got
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// A command runs in one unit of work: the events its repositories raise are
// staged in the command's transaction, as the webhooks of the app and as
// NATS messages with the same ID, the subject, headers and body they had
// before commands ran on writ; a command that fails stages nothing.
func TestCommandsStageTheirEventsWithTheChange(t *testing.T) {
	db := casktest.Open(t, "WARD_TEST_DATABASE_URL", migrations.FS)
	ctx := t.Context()
	queue, err := webhook.NewQueue(db)
	if err != nil {
		t.Fatal(err)
	}
	box, err := outbox.New(db.Pool(), outbox.Config{Table: eventTable, Dialect: outbox.Postgres})
	if err != nil {
		t.Fatal(err)
	}
	hookStore := persistence.NewWebhookRepository(db)
	pub := webhook.NewPublisher(queue, webhook.NewWebhooks(hookStore, clock.System{})).WithNATS(box.TxPublisher(db.TxOf), "test.events")
	appStore := persistence.NewAppRepository(db)
	unit := usecase.NewUnit(db, pub, webhook.Mapper(appStore))
	clk := clock.System{}
	service := &machines.Service{
		Apps: appStore, Users: changes.NewUsers(persistence.NewUserRepository(db), unit, clk), Orgs: persistence.NewOrgRepository(db),
		Machines: changes.NewMachines(persistence.NewMachineRepository(db), unit, clk), Tx: unit, Clock: clk,
		Layers: []writ.Layer{writ.Log(slog.New(slog.DiscardHandler), writ.RefusedWhen(usecase.Refused(func(error) int { return 404 })))},
	}

	a, err := app.New(uuid.NewV7(), "Shop", clk.Now())
	if err != nil {
		t.Fatal(err)
	}
	if err := appStore.Add(ctx, a); err != nil {
		t.Fatal(err)
	}
	hook, err := app.NewWebhook(uuid.NewV7(), a.ID(), app.WebhookSpec{URL: "https://shop.example.test/hooks"}, true, clk.Now())
	if err != nil {
		t.Fatal(err)
	}
	if err := hookStore.Add(ctx, hook); err != nil {
		t.Fatal(err)
	}

	m, err := service.Create(ctx, a.ID(), machines.NewMachine{Kind: "agent", Name: "Helper"})
	if err != nil {
		t.Fatal(err)
	}
	// Neither a key, which is no news, nor a refused command stages a thing.
	if _, err := service.CreateEnrollmentCode(ctx, a.ID(), m.ID()); err != nil {
		t.Fatal(err)
	}
	if err := service.Delete(ctx, machines.Caller{AppID: uuid.NewV7()}, m.ID()); !errors.Is(err, machine.ErrNotFound) {
		t.Fatalf("delete from another app: %v", err)
	}
	if _, err := service.SetDisabled(ctx, machines.Caller{AppID: a.ID()}, m.ID(), true); err != nil {
		t.Fatal(err)
	}

	rows, err := db.Pool().QueryContext(ctx, `SELECT id, tenant, order_key, event_type, payload FROM webhooks ORDER BY seq`)
	if err != nil {
		t.Fatal(err)
	}
	type queued struct {
		id, tenant, key, kind string
		payload               []byte
	}
	var hooks []queued
	for rows.Next() {
		var q queued
		if err := rows.Scan(&q.id, &q.tenant, &q.key, &q.kind, &q.payload); err != nil {
			t.Fatal(err)
		}
		hooks = append(hooks, q)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	if len(hooks) != 2 || hooks[0].kind != string(event.MachineCreated) || hooks[1].kind != string(event.MachineUpdated) {
		t.Fatalf("webhooks %+v", hooks)
	}

	out := &relayed{}
	relay := box.Relay(out, outbox.RelayConfig{Interval: 20 * time.Millisecond, Logger: slog.New(slog.DiscardHandler)})
	if err := relay.Start(ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = relay.Shutdown(context.Background()) })
	msgs := out.wait(t, 2)
	if len(msgs) != 2 {
		t.Fatalf("relayed %d", len(msgs))
	}
	for i, msg := range msgs {
		q := hooks[i]
		var body event.Message[event.MachineData]
		if err := json.Unmarshal(msg.Payload, &body); err != nil {
			t.Fatal(err)
		}
		headers := map[string]string{dove.HeaderContentType: "application/json", event.HeaderType: q.kind, event.HeaderApp: a.ID().String()}
		if msg.ID != q.id || q.tenant != hook.ID().String() || msg.Key != m.PublicID() || q.key != m.PublicID() ||
			msg.Topic != event.Subject("test.events", a.ID().String(), event.Type(q.kind)) || !maps.Equal(msg.Headers, headers) ||
			string(msg.Payload) != string(q.payload) || string(body.Type) != q.kind || body.Data.AppID != a.ID().String() ||
			body.Data.Machine.MachineID != m.PublicID() || body.Data.Machine.Kind != "agent" || body.Data.Machine.DisplayName != "Helper" {
			t.Fatalf("message %d: %+v %+v %s", i, msg, q, msg.Payload)
		}
	}
	var disabled event.Message[event.MachineData]
	if err := json.Unmarshal(msgs[1].Payload, &disabled); err != nil || !disabled.Data.Machine.Disabled {
		t.Fatalf("disabled %+v %v", disabled, err)
	}
}
