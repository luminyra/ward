package access

import (
	"context"
	"uuid"
)

// RemoveMember takes the user UserID out of the organization OrgID of the
// app AppID's pool, or fails with org.ErrNotMember.
type RemoveMember struct{ AppID, OrgID, UserID uuid.UUID }

type removeMember struct{ s *Service }

func (h removeMember) Handle(ctx context.Context, c RemoveMember) (struct{}, error) {
	if _, err := h.s.Get(ctx, c.AppID, c.OrgID); err != nil {
		return struct{}{}, err
	}
	return struct{}{}, h.s.Orgs.RemoveMember(ctx, c.OrgID, c.UserID)
}
