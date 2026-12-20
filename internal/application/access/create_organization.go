package access

import (
	"context"
	"uuid"

	"github.com/luminyra/ward/internal/domain/org"
)

// CreateOrganization makes an organization named Name in the pool of the
// app AppID.
type CreateOrganization struct {
	AppID uuid.UUID
	Name  string
}

type createOrganization struct{ s *Service }

func (h createOrganization) Handle(ctx context.Context, c CreateOrganization) (*org.Organization, error) {
	a, err := h.s.Apps.Get(ctx, c.AppID)
	if err != nil {
		return nil, err
	}
	o, err := org.New(uuid.NewV7(), a.PoolID(), c.Name, h.s.Clock.Now())
	if err != nil {
		return nil, err
	}
	return o, h.s.Orgs.Add(ctx, o)
}
