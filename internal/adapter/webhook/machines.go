package webhook

import (
	"context"
	"encoding/json"
	"uuid"

	"github.com/luminyra/dove"
	"github.com/luminyra/ward/event"
	"github.com/luminyra/ward/internal/application/accounts"
	"github.com/luminyra/ward/internal/domain/machine"
	"github.com/luminyra/ward/pkg/clock"
)

// machineOf is what an app sees of a machine. A change of its keys or
// grants alone is no news.
func machineOf(m *machine.Machine) event.Machine {
	out := event.Machine{MachineID: m.PublicID(), Kind: m.Kind(), DisplayName: m.Name(), Disabled: m.Disabled()}
	if id := m.OwnerID(); id != (uuid.UUID{}) {
		out.OwnerUserID = id.String()
	}
	if id := m.OrgID(); id != (uuid.UUID{}) {
		out.OrganizationID = id.String()
	}
	return out
}

// Machines is a machine.Repository that stages a webhook for every machine
// made, changed or deleted through it, to the machine's app, in the
// transaction of the change. The news of one machine arrives in order, as a
// user's does, keyed by its ID.
type Machines struct {
	machine.Repository
	tx        accounts.Transactor
	publisher dove.Publisher
	clock     clock.Clock
}

// NewMachines watches repo. tx runs the transactions repo joins, and
// publisher must stage in the transaction of the publishing context.
func NewMachines(repo machine.Repository, tx accounts.Transactor, publisher dove.Publisher, clk clock.Clock) *Machines {
	return &Machines{Repository: repo, tx: tx, publisher: publisher, clock: clk}
}

func (r *Machines) Add(ctx context.Context, m *machine.Machine) error {
	return r.tx.Tx(ctx, func(ctx context.Context) error {
		if err := r.Repository.Add(ctx, m); err != nil {
			return err
		}
		return r.stage(ctx, event.MachineCreated, m.AppID(), machineOf(m))
	})
}

func (r *Machines) Update(ctx context.Context, id uuid.UUID, fn func(*machine.Machine) error) error {
	return r.tx.Tx(ctx, func(ctx context.Context) error {
		var appID uuid.UUID
		var before, after event.Machine
		err := r.Repository.Update(ctx, id, func(m *machine.Machine) error {
			appID, before = m.AppID(), machineOf(m)
			if err := fn(m); err != nil {
				return err
			}
			after = machineOf(m)
			return nil
		})
		if err != nil || before == after {
			return err
		}
		return r.stage(ctx, event.MachineUpdated, appID, after)
	})
}

func (r *Machines) Delete(ctx context.Context, id uuid.UUID) error {
	return r.tx.Tx(ctx, func(ctx context.Context) error {
		m, err := r.Repository.Get(ctx, id)
		if err != nil {
			return err
		}
		if err := r.Repository.Delete(ctx, id); err != nil {
			return err
		}
		return r.stage(ctx, event.MachineDeleted, m.AppID(), machineOf(m))
	})
}

// DeleteOwnedBy deletes every machine the user owns, telling of each, as a
// user who is deleted takes their machines along.
func (r *Machines) DeleteOwnedBy(ctx context.Context, userID uuid.UUID) error {
	return r.tx.Tx(ctx, func(ctx context.Context) error {
		ids, err := r.OwnedBy(ctx, userID)
		if err != nil {
			return err
		}
		for _, id := range ids {
			if err := r.Delete(ctx, id); err != nil {
				return err
			}
		}
		return nil
	})
}

func (r *Machines) stage(ctx context.Context, kind event.Type, appID uuid.UUID, m event.Machine) error {
	body, err := json.Marshal(event.Message[event.MachineData]{
		Type: kind, Timestamp: r.clock.Now().UTC(), Data: event.MachineData{AppID: appID.String(), Machine: m},
	})
	if err != nil {
		return err
	}
	return r.publisher.Publish(ctx, dove.Message{
		Topic: Topic, Key: m.MachineID, Payload: body,
		Headers: map[string]string{appHeader: appID.String(), typeHeader: string(kind)},
	})
}
