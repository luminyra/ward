package changes

import (
	"context"
	"uuid"

	"github.com/luminyra/ward/internal/domain/machine"
	"github.com/luminyra/ward/pkg/clock"
)

// Machines is a machine.Repository that raises a machine.Changed for every
// machine made, changed in a way its Snapshot shows, or deleted through it.
type Machines struct {
	machine.Repository
	unit  Unit
	clock clock.Clock
}

// NewMachines watches repo, whose transactions unit runs.
func NewMachines(repo machine.Repository, unit Unit, clk clock.Clock) *Machines {
	return &Machines{Repository: repo, unit: unit, clock: clk}
}

func (r *Machines) Add(ctx context.Context, m *machine.Machine) error {
	return r.unit.Tx(ctx, func(ctx context.Context) error {
		if err := r.Repository.Add(ctx, m); err != nil {
			return err
		}
		return r.unit.Raise(ctx, m.Changed(machine.CreatedEvent, r.clock.Now()))
	})
}

func (r *Machines) Update(ctx context.Context, id uuid.UUID, fn func(*machine.Machine) error) error {
	return r.unit.Tx(ctx, func(ctx context.Context) error {
		var changed *machine.Changed
		err := r.Repository.Update(ctx, id, func(m *machine.Machine) error {
			before := m.Snapshot()
			if err := fn(m); err != nil {
				return err
			}
			changed = nil
			if m.Snapshot() != before {
				changed = m.Changed(machine.UpdatedEvent, r.clock.Now())
			}
			return nil
		})
		if err != nil || changed == nil {
			return err
		}
		return r.unit.Raise(ctx, changed)
	})
}

func (r *Machines) Delete(ctx context.Context, id uuid.UUID) error {
	return r.unit.Tx(ctx, func(ctx context.Context) error {
		m, err := r.Get(ctx, id)
		if err != nil {
			return err
		}
		if err := r.Repository.Delete(ctx, id); err != nil {
			return err
		}
		return r.unit.Raise(ctx, m.Changed(machine.DeletedEvent, r.clock.Now()))
	})
}

// DeleteOwnedBy deletes every machine the user owns, raising the event of
// each, as a user who is deleted takes their machines along.
func (r *Machines) DeleteOwnedBy(ctx context.Context, userID uuid.UUID) error {
	return r.unit.Tx(ctx, func(ctx context.Context) error {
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
