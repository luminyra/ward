package machines

import (
	"context"
	"uuid"

	"github.com/luminyra/ward/internal/domain/machine"
)

// UpdateMachine gives the machine ID of the app AppID the name Name and
// Grants.
type UpdateMachine struct {
	AppID, ID uuid.UUID
	Name      string
	Grants    machine.Grants
}

type updateMachine struct{ s *Service }

func (h updateMachine) Handle(ctx context.Context, c UpdateMachine) (*machine.Machine, error) {
	return h.s.change(ctx, Caller{AppID: c.AppID}, c.ID, machine.Updated, func(m *machine.Machine) error {
		return m.Update(c.Name, c.Grants, h.s.Clock.Now())
	})
}
