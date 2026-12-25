package changes_test

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"uuid"

	"github.com/luminyra/dove"
	"github.com/luminyra/ward/event"
	"github.com/luminyra/ward/internal/adapter/changes"
	"github.com/luminyra/ward/internal/adapter/webhook"
	"github.com/luminyra/ward/internal/domain/machine"
	"github.com/luminyra/ward/internal/domain/user"
	"github.com/luminyra/ward/pkg/clock"
)

// machineStore holds machines, and is the transaction and outbox around
// them.
type machineStore struct {
	machine.Repository
	held   map[uuid.UUID]*machine.Machine
	staged []dove.Message
	fail   error
}

func (s *machineStore) Tx(ctx context.Context, fn func(context.Context) error) error { return fn(ctx) }

func (s *machineStore) Publish(_ context.Context, msgs ...dove.Message) error {
	s.staged = append(s.staged, msgs...)
	return nil
}

func (s *machineStore) Add(_ context.Context, m *machine.Machine) error {
	if s.fail != nil {
		return s.fail
	}
	s.held[m.ID()] = m
	return nil
}

func (s *machineStore) Get(_ context.Context, id uuid.UUID) (*machine.Machine, error) {
	m, ok := s.held[id]
	if !ok {
		return nil, machine.ErrNotFound
	}
	return m, nil
}

func (s *machineStore) Update(ctx context.Context, id uuid.UUID, fn func(*machine.Machine) error) error {
	m, err := s.Get(ctx, id)
	if err != nil {
		return err
	}
	c := *m
	if err := fn(&c); err != nil {
		return err
	}
	s.held[id] = &c
	return s.fail
}

func (s *machineStore) Delete(_ context.Context, id uuid.UUID) error {
	if s.fail != nil {
		return s.fail
	}
	delete(s.held, id)
	return nil
}

func (s *machineStore) OwnedBy(_ context.Context, userID uuid.UUID) ([]uuid.UUID, error) {
	var ids []uuid.UUID
	for id, m := range s.held {
		if m.OwnerID() == userID {
			ids = append(ids, id)
		}
	}
	return ids, s.fail
}

func (s *machineStore) kinds(t *testing.T) string {
	t.Helper()
	var kinds []string
	for _, m := range s.staged {
		var b event.Message[event.MachineData]
		if err := json.Unmarshal(m.Payload, &b); err != nil {
			t.Fatal(err)
		}
		kinds = append(kinds, string(b.Type))
	}
	return strings.Join(kinds, " ")
}

func newMachine(t *testing.T, appID, ownerID uuid.UUID) *machine.Machine {
	t.Helper()
	m, err := machine.Create(machine.New{ID: uuid.NewV7(), AppID: appID, PoolID: appID, Kind: "agent", Name: "Helper", OwnerID: ownerID}, now)
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func TestMachinesTellWhatTheirAppCanSee(t *testing.T) {
	s := &machineStore{held: map[uuid.UUID]*machine.Machine{}}
	machines := changes.NewMachines(s, unitOf(s, s, nil), clock.Fixed(now))
	ctx := t.Context()
	shop, owner := uuid.NewV7(), uuid.NewV7()
	m := newMachine(t, shop, owner)
	if err := machines.Add(ctx, m); err != nil {
		t.Fatal(err)
	}
	// Grants alone are no news; a new name and a stop are.
	if err := machines.Update(ctx, m.ID(), func(m *machine.Machine) error {
		return m.Update("Helper", machine.Grants{Roles: []string{"reader"}}, now)
	}); err != nil {
		t.Fatal(err)
	}
	if err := machines.Update(ctx, m.ID(), func(m *machine.Machine) error { m.Disable(now); return nil }); err != nil {
		t.Fatal(err)
	}
	if err := machines.Delete(ctx, m.ID()); err != nil {
		t.Fatal(err)
	}
	if got := s.kinds(t); got != "machine.created machine.updated machine.deleted" {
		t.Fatalf("staged %s", got)
	}
	for _, msg := range s.staged {
		var b event.Message[event.MachineData]
		if err := json.Unmarshal(msg.Payload, &b); err != nil {
			t.Fatal(err)
		}
		if msg.Topic != webhook.Topic || msg.Key != m.PublicID() || msg.Headers["ward-app-id"] != shop.String() ||
			!b.Timestamp.Equal(now) || b.Data.AppID != shop.String() || b.Data.Machine.MachineID != m.PublicID() || b.Data.UserID != m.PublicID() ||
			b.Data.Machine.OwnerUserID != owner.String() || b.Data.Machine.OrganizationID != "" || b.Data.Machine.DisplayName != "Helper" {
			t.Fatalf("%+v %+v", msg, b)
		}
	}
}

func TestMachinesTellNothingOfAFailedChange(t *testing.T) {
	boom := errors.New("boom")
	s := &machineStore{held: map[uuid.UUID]*machine.Machine{}}
	machines := changes.NewMachines(s, unitOf(s, s, nil), clock.Fixed(now))
	ctx := t.Context()
	m := newMachine(t, uuid.NewV7(), uuid.UUID{})
	s.held[m.ID()] = m
	s.fail = boom
	for name, err := range map[string]error{
		"add":    machines.Add(ctx, newMachine(t, uuid.NewV7(), uuid.UUID{})),
		"update": machines.Update(ctx, m.ID(), func(m *machine.Machine) error { m.Disable(now); return nil }),
		"fn":     machines.Update(ctx, m.ID(), func(*machine.Machine) error { return boom }),
		"delete": machines.Delete(ctx, m.ID()),
		"owned":  machines.DeleteOwnedBy(ctx, uuid.NewV7()),
	} {
		if !errors.Is(err, boom) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if err := machines.Delete(ctx, uuid.NewV7()); !errors.Is(err, machine.ErrNotFound) {
		t.Errorf("delete of an unknown machine: %v", err)
	}
	if len(s.staged) != 0 {
		t.Fatalf("staged %+v", s.staged)
	}
}

// A deleted user takes the machines they own along, and their apps hear of
// each machine before they hear of the user.
func TestUsersTakeTheirMachinesAlong(t *testing.T) {
	shop := uuid.NewV7()
	people := &store{shared: []uuid.UUID{shop}}
	things := &machineStore{held: map[uuid.UUID]*machine.Machine{}}
	// One outbox for both, as in ward.
	unit := unitOf(people, people, people)
	users := changes.NewUsers(people, unit, clock.Fixed(now)).WithMachines(changes.NewMachines(things, unit, clock.Fixed(now)))
	u, err := user.Register(uuid.NewV7(), shop, user.RestoreEmail("ada@example.test").Identifier(), "Ada", "hash", now)
	if err != nil {
		t.Fatal(err)
	}
	people.held = u
	mine, theirs := newMachine(t, shop, u.ID()), newMachine(t, shop, uuid.NewV7())
	things.held[mine.ID()], things.held[theirs.ID()] = mine, theirs
	if err := users.Delete(t.Context(), u.ID()); err != nil {
		t.Fatal(err)
	}
	if _, kept := things.held[theirs.ID()]; !kept || len(things.held) != 1 {
		t.Fatalf("machines left %v", things.held)
	}
	if len(people.staged) != 2 || people.staged[0].Headers["ward-event-type"] != string(event.MachineDeleted) ||
		people.staged[1].Headers["ward-event-type"] != string(event.UserDeleted) {
		t.Fatalf("staged %+v", people.staged)
	}
}
