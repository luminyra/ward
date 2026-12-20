package machines

import (
	"context"
	"uuid"

	"github.com/luminyra/ward/internal/domain/machine"
	"github.com/luminyra/ward/internal/domain/org"
	"github.com/luminyra/ward/internal/domain/user"
)

// CreateMachine makes Machine a machine of the app AppID, owned by a user
// of its pool or by the app, and acting in an organization of the pool or
// none.
type CreateMachine struct {
	AppID   uuid.UUID
	Machine NewMachine
}

type createMachine struct{ s *Service }

func (h createMachine) Handle(ctx context.Context, c CreateMachine) (*machine.Machine, error) {
	s, n := h.s, c.Machine
	a, err := s.Apps.Get(ctx, c.AppID)
	if err != nil {
		return nil, err
	}
	m, err := machine.Create(machine.New{
		ID: uuid.NewV7(), AppID: a.ID(), PoolID: a.PoolID(), Kind: n.Kind, Name: n.Name, OwnerID: n.OwnerID, OrgID: n.OrgID, Grants: n.Grants,
	}, s.Clock.Now())
	if err != nil {
		return nil, err
	}
	if n.OwnerID != (uuid.UUID{}) {
		u, err := s.Users.Get(ctx, n.OwnerID)
		if err != nil {
			return nil, err
		}
		if u.PoolID() != a.PoolID() {
			return nil, user.ErrNotFound
		}
	}
	if n.OrgID != (uuid.UUID{}) {
		o, err := s.Orgs.Get(ctx, n.OrgID)
		if err != nil {
			return nil, err
		}
		if o.PoolID() != a.PoolID() {
			return nil, org.ErrNotFound
		}
	}
	if err := s.Machines.Add(ctx, m); err != nil {
		return nil, err
	}
	return m, s.record(ctx, m.ID(), machine.Created)
}
