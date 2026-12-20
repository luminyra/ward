package access

import (
	"context"
	"uuid"
)

// DeleteOrganization removes the organization OrgID of the app AppID's
// pool, with its memberships.
type DeleteOrganization struct{ AppID, OrgID uuid.UUID }

type deleteOrganization struct{ s *Service }

func (h deleteOrganization) Handle(ctx context.Context, c DeleteOrganization) (struct{}, error) {
	if _, err := h.s.Get(ctx, c.AppID, c.OrgID); err != nil {
		return struct{}{}, err
	}
	return struct{}{}, h.s.Orgs.Delete(ctx, c.OrgID)
}
