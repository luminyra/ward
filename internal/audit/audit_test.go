package audit

import (
	"database/sql"
	"encoding/json/jsontext"
	"errors"
	"testing"
	"time"
	"uuid"

	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/luminyra/cask"
	"github.com/luminyra/seal"
	"github.com/luminyra/ward/internal/store"
)

func TestEnvelopeOrigin(t *testing.T) {
	tenant, actor := uuid.NewV7(), uuid.NewV7()
	fixture := store.AuditEvent{
		ID: uuid.NewV7(), TenantID: &tenant, ActorKind: "user", ActorID: &actor,
		Action: "user.created", TargetID: &actor, TargetKind: "user", Outcome: "success",
		Detail: cask.JSON[jsontext.Value]{V: jsontext.Value(`{}`)}, CreatedAt: time.Now(),
	}
	origin := &seal.Claims{Tenant: uuid.NewV7().String(), Subject: uuid.NewV7().String()}
	msg, err := envelope(seal.WithClaims(t.Context(), origin), fixture)
	if err != nil || msg.ID != fixture.ID.String() || msg.Topic != Topic || msg.Key != tenant.String() ||
		msg.Headers["tenant"] != origin.Tenant || msg.Headers["subject"] != origin.Subject || len(msg.Payload) == 0 {
		t.Fatal("the event target replaced its verified origin")
	}
	fixture.TenantID, fixture.ActorID = nil, nil
	msg, err = envelope(t.Context(), fixture)
	if err != nil || msg.Headers["subject"] != "system" || msg.Headers["tenant"] != "" {
		t.Fatal("origin without a verified caller did not identify the system")
	}
	fixture.Detail.V = jsontext.Value(`not-json`)
	if _, err := envelope(t.Context(), fixture); err == nil {
		t.Fatal("invalid audit detail was encoded")
	}
}

func TestRecordRequiresTransaction(t *testing.T) {
	pool, err := sql.Open("pgx", "postgres://localhost/ward?sslmode=disable")
	if err != nil {
		t.Fatal("could not open unused database handle")
	}
	defer pool.Close()
	db, err := cask.New(pool, cask.Config{Dialect: cask.Postgres})
	if err != nil {
		t.Fatal("cannot configure the fixture database")
	}
	if err := New(store.New(db), nil).Record(t.Context(), store.AuditEvent{}); !errors.Is(err, errTransaction) {
		t.Fatal("audit accepted a write outside the caller's transaction")
	}
}
