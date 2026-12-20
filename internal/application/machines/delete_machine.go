package machines

import (
	"context"
	"uuid"
)

// DeleteMachine removes the machine ID that By reaches, with its keys, for
// good.
type DeleteMachine struct {
	By Caller
	ID uuid.UUID
}

type deleteMachine struct{ s *Service }

func (h deleteMachine) Handle(ctx context.Context, c DeleteMachine) (struct{}, error) {
	if _, err := h.s.Get(ctx, c.By, c.ID); err != nil {
		return struct{}{}, err
	}
	return struct{}{}, h.s.Machines.Delete(ctx, c.ID)
}
