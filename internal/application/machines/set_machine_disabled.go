package machines

import (
	"context"
	"uuid"

	"github.com/luminyra/ward/internal/domain/machine"
)

// SetMachineDisabled stops the machine ID that By reaches getting tokens,
// or lets it again. A user may only stop one.
type SetMachineDisabled struct {
	By       Caller
	ID       uuid.UUID
	Disabled bool
}

type setMachineDisabled struct{ s *Service }

func (h setMachineDisabled) Handle(ctx context.Context, c SetMachineDisabled) (*machine.Machine, error) {
	if !c.Disabled && c.By.UserID != (uuid.UUID{}) {
		return nil, machine.ErrNotFound
	}
	kind := machine.Enabled
	if c.Disabled {
		kind = machine.Disabled
	}
	return h.s.change(ctx, c.By, c.ID, kind, func(m *machine.Machine) error {
		if c.Disabled {
			m.Disable(h.s.Clock.Now())
		} else {
			m.Enable(h.s.Clock.Now())
		}
		return nil
	})
}
