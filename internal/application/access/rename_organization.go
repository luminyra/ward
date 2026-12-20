package access

import (
	"context"
	"uuid"

	"github.com/luminyra/ward/internal/domain/org"
)

// RenameOrganization gives the organization OrgID of the app AppID's pool
// the name Name.
type RenameOrganization struct {
	AppID, OrgID uuid.UUID
	Name         string
}

type renameOrganization struct{ s *Service }

func (h renameOrganization) Handle(ctx context.Context, c RenameOrganization) (*org.Organization, error) {
	o, err := h.s.Get(ctx, c.AppID, c.OrgID)
	if err != nil {
		return nil, err
	}
	if err := o.Rename(c.Name); err != nil {
		return nil, err
	}
	return o, h.s.Orgs.Rename(ctx, o)
}
