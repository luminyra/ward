package access

import (
	"context"
	"uuid"

	"github.com/luminyra/ward/internal/domain/org"
)

// SetMember adds the user UserID of the app AppID's pool to the
// organization OrgID with Roles, or gives a member those in place of
// theirs.
type SetMember struct {
	AppID, OrgID, UserID uuid.UUID
	Roles                []string
}

// Validate checks the roles.
func (c SetMember) Validate() error {
	_, err := org.ParseRoles(c.Roles)
	return err
}

type setMember struct{ s *Service }

func (h setMember) Handle(ctx context.Context, c SetMember) (org.Member, error) {
	roles, err := org.ParseRoles(c.Roles)
	if err != nil {
		return org.Member{}, err
	}
	o, err := h.s.Get(ctx, c.AppID, c.OrgID)
	if err != nil {
		return org.Member{}, err
	}
	if err := h.s.inPool(ctx, o.PoolID(), c.UserID); err != nil {
		return org.Member{}, err
	}
	return h.s.Orgs.SetMember(ctx, c.OrgID, org.Member{UserID: c.UserID, Roles: roles, JoinedAt: h.s.Clock.Now()})
}
