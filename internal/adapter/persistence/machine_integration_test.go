//go:build integration

package persistence_test

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"slices"
	"testing"
	"time"
	"uuid"

	"github.com/luminyra/cask/casktest"
	"github.com/luminyra/ward/internal/adapter/persistence"
	"github.com/luminyra/ward/internal/adapter/persistence/migrations"
	"github.com/luminyra/ward/internal/domain/activity"
	"github.com/luminyra/ward/internal/domain/machine"
	"github.com/luminyra/ward/internal/domain/org"
)

func publicKeyPEM(t *testing.T) string {
	t.Helper()
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	der, err := x509.MarshalPKIXPublicKey(key.Public())
	if err != nil {
		t.Fatal(err)
	}
	return string(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der}))
}

func TestMachines(t *testing.T) {
	db := casktest.Open(t, "WARD_TEST_DATABASE_URL", migrations.FS)
	repo := persistence.NewMachineRepository(db)
	orgs := persistence.NewOrgRepository(db)
	ctx := t.Context()
	shop, blog := newApp(t, db), newApp(t, db)
	now := time.Now().Truncate(time.Microsecond)

	acme, _ := org.New(uuid.NewV7(), shop.PoolID(), "Acme", now)
	if err := orgs.Add(ctx, acme); err != nil {
		t.Fatal(err)
	}
	owner := newUser(t, db, shop.ID(), "ada@example.test").ID()
	create := func(a uuid.UUID, ownerID, orgID uuid.UUID, g machine.Grants) *machine.Machine {
		t.Helper()
		m, err := machine.Create(machine.New{ID: uuid.NewV7(), AppID: a, PoolID: shop.PoolID(), Kind: "agent", Name: "Helper",
			OwnerID: ownerID, OrgID: orgID, Grants: g}, now)
		if err != nil {
			t.Fatal(err)
		}
		if err := repo.Add(ctx, m); err != nil {
			t.Fatal(err)
		}
		return m
	}
	agent := create(shop.ID(), owner, acme.ID(), machine.Grants{Roles: []string{"member"}, OrgRoles: []string{"writer"}, Scopes: []string{"chat.write"}})
	bot := create(shop.ID(), uuid.UUID{}, uuid.UUID{}, machine.Grants{})
	create(blog.ID(), uuid.UUID{}, uuid.UUID{}, machine.Grants{})

	got, err := repo.Get(ctx, agent.ID())
	if err != nil || got.OwnerID() != owner || got.OrgID() != acme.ID() || !slices.Equal(got.OrgRoles, []string{"writer"}) ||
		!slices.Equal(got.Scopes, []string{"chat.write"}) || got.Kind() != "agent" || !got.CreatedAt().Equal(now) {
		t.Fatalf("got %+v, %v", got, err)
	}
	if _, err := repo.Get(ctx, uuid.NewV7()); !errors.Is(err, machine.ErrNotFound) {
		t.Fatalf("unknown: %v", err)
	}

	// Keys, with their limits and uses.
	k, err := machine.NewKey(publicKeyPEM(t), "laptop", nil, now)
	if err != nil {
		t.Fatal(err)
	}
	if err := repo.AddKey(ctx, agent.ID(), k); err != nil {
		t.Fatal(err)
	}
	if err := repo.AddKey(ctx, agent.ID(), k); !errors.Is(err, machine.ErrKeyExists) {
		t.Fatalf("again: %v", err)
	}
	if err := repo.KeyUsed(ctx, agent.ID(), k.ID, now); err != nil {
		t.Fatal(err)
	}
	got, _ = repo.Get(ctx, agent.ID())
	if stored := got.Key(k.ID); stored == nil || stored.Name != "laptop" || stored.Algorithm != machine.ES256 ||
		stored.LastUsedAt == nil || machine.Thumbprint(stored.Public) != k.ID {
		t.Fatalf("key: %+v", got.Keys())
	}

	// Updates lock and save what changed; a failure saves nothing.
	failure := errors.New("refused")
	if err := repo.Update(ctx, agent.ID(), func(*machine.Machine) error { return failure }); !errors.Is(err, failure) {
		t.Fatal(err)
	}
	if err := repo.Update(ctx, agent.ID(), func(m *machine.Machine) error {
		m.Disable(now)
		return m.Update("Helper 2", machine.Grants{Scopes: []string{"a", "b"}}, now)
	}); err != nil {
		t.Fatal(err)
	}
	if got, _ := repo.Get(ctx, agent.ID()); !got.Disabled() || got.Name() != "Helper 2" || len(got.Roles) != 0 || len(got.Keys()) != 1 {
		t.Fatalf("updated: %+v", got)
	}
	if err := repo.Update(ctx, uuid.NewV7(), func(*machine.Machine) error { return nil }); !errors.Is(err, machine.ErrNotFound) {
		t.Fatal(err)
	}

	// Lists, by app and owner.
	if all, err := repo.List(ctx, shop.ID(), uuid.UUID{}, uuid.UUID{}, 10); err != nil || len(all) != 2 || all[0].ID() != agent.ID() || len(all[0].Keys()) != 1 {
		t.Fatalf("list: %v %v", all, err)
	}
	if after, _ := repo.List(ctx, shop.ID(), uuid.UUID{}, agent.ID(), 10); len(after) != 1 || after[0].ID() != bot.ID() {
		t.Fatalf("after: %v", after)
	}
	if mine, _ := repo.List(ctx, shop.ID(), owner, uuid.UUID{}, 10); len(mine) != 1 {
		t.Fatalf("owned: %v", mine)
	}
	if ids, err := repo.OwnedBy(ctx, owner); err != nil || !slices.Equal(ids, []uuid.UUID{agent.ID()}) {
		t.Fatalf("owned by: %v %v", ids, err)
	}

	// Enrollment codes work once, before they expire.
	code := machine.NewEnrollmentCode(now, time.Hour)
	digest, ok := machine.EnrollmentDigest(code.Code)
	if !ok {
		t.Fatal("digest")
	}
	if err := repo.SetEnrollment(ctx, bot.ID(), digest, code.ExpiresAt); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.TakeEnrollment(ctx, digest, now.Add(2*time.Hour)); !errors.Is(err, machine.ErrInvalidEnrollment) {
		t.Fatalf("expired: %v", err)
	}
	if id, err := repo.TakeEnrollment(ctx, digest, now); err != nil || id != bot.ID() {
		t.Fatalf("take: %v %v", id, err)
	}
	if _, err := repo.TakeEnrollment(ctx, digest, now); !errors.Is(err, machine.ErrInvalidEnrollment) {
		t.Fatalf("twice: %v", err)
	}

	// Assertions work once, and are forgotten once expired.
	if err := repo.UseAssertion(ctx, agent.ID(), "jti-1", now.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	if err := repo.UseAssertion(ctx, agent.ID(), "jti-1", now.Add(time.Minute)); !errors.Is(err, machine.ErrReplayed) {
		t.Fatalf("replayed: %v", err)
	}
	if err := repo.SetEnrollment(ctx, bot.ID(), digest, now.Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	if n, err := repo.DeleteExpired(ctx, now.Add(time.Hour)); err != nil || n != 2 {
		t.Fatalf("deleted %d: %v", n, err)
	}

	// Events.
	for _, kind := range []machine.EventKind{machine.Created, machine.KeyAdded} {
		e := machine.NewEvent(activity.WithClient(ctx, activity.Client{IP: "203.0.113.1", UserAgent: "agent/1"}), agent.ID(), kind, now)
		if err := repo.AddEvent(ctx, e); err != nil {
			t.Fatal(err)
		}
	}
	events, err := repo.Events(ctx, agent.ID(), uuid.UUID{}, 10)
	if err != nil || len(events) != 2 || events[0].Kind != machine.KeyAdded || events[0].Client.IP != "203.0.113.1" {
		t.Fatalf("events: %v %v", events, err)
	}
	if older, _ := repo.Events(ctx, agent.ID(), events[0].ID, 10); len(older) != 1 || older[0].Kind != machine.Created {
		t.Fatalf("older: %v", older)
	}
	if n, err := repo.DeleteEventsBefore(ctx, now.Add(time.Second)); err != nil || n != 2 {
		t.Fatalf("deleted events %d: %v", n, err)
	}

	// Keys go, and an organization deleted takes its roles.
	if err := repo.DeleteKey(ctx, agent.ID(), k.ID); err != nil {
		t.Fatal(err)
	}
	if err := repo.DeleteKey(ctx, agent.ID(), k.ID); !errors.Is(err, machine.ErrKeyNotFound) {
		t.Fatalf("again: %v", err)
	}
	if err := repo.Update(ctx, agent.ID(), func(m *machine.Machine) error {
		return m.Update("Helper", machine.Grants{OrgRoles: []string{"writer"}}, now)
	}); err != nil {
		t.Fatal(err)
	}
	if err := orgs.Delete(ctx, acme.ID()); err != nil {
		t.Fatal(err)
	}
	if got, _ := repo.Get(ctx, agent.ID()); got.OrgID() != (uuid.UUID{}) || got.OrgRoles != nil {
		t.Fatalf("after the organization: %+v", got)
	}
	if err := repo.Delete(ctx, agent.ID()); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.Get(ctx, agent.ID()); !errors.Is(err, machine.ErrNotFound) {
		t.Fatal(err)
	}
}
