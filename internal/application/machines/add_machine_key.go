package machines

import (
	"context"
	"time"
	"uuid"

	"github.com/luminyra/ward/internal/domain/machine"
)

// AddMachineKey registers PublicKey, named Name and expiring at ExpiresAt
// unless it is nil, as a key of the machine ID of the app AppID.
type AddMachineKey struct {
	AppID, ID uuid.UUID
	PublicKey string
	Name      string
	ExpiresAt *time.Time
}

type addMachineKey struct{ s *Service }

func (h addMachineKey) Handle(ctx context.Context, c AddMachineKey) (*machine.Key, error) {
	k, err := machine.NewKey(c.PublicKey, c.Name, c.ExpiresAt, h.s.Clock.Now())
	if err != nil {
		return nil, err
	}
	m, err := h.s.Get(ctx, Caller{AppID: c.AppID}, c.ID)
	if err != nil {
		return nil, err
	}
	return k, h.s.addKey(ctx, m, k, machine.KeyAdded)
}
