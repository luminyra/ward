package machines

import (
	"context"
	"uuid"

	"github.com/luminyra/ward/internal/domain/machine"
)

// DeleteMachineKey removes the key KeyID of the machine ID that By reaches.
type DeleteMachineKey struct {
	By    Caller
	ID    uuid.UUID
	KeyID string
}

type deleteMachineKey struct{ s *Service }

func (h deleteMachineKey) Handle(ctx context.Context, c DeleteMachineKey) (struct{}, error) {
	if _, err := h.s.Get(ctx, c.By, c.ID); err != nil {
		return struct{}{}, err
	}
	if err := h.s.Machines.DeleteKey(ctx, c.ID, c.KeyID); err != nil {
		return struct{}{}, err
	}
	return struct{}{}, h.s.record(ctx, c.ID, machine.KeyRemoved)
}
