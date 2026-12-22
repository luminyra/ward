package access

import (
	"context"
	"uuid"

	"github.com/luminyra/ward/internal/domain/org"
)

// SetRoles gives the user UserID of the app AppID's pool Roles in the app,
// in place of any they had. The command returns the roles as kept.
type SetRoles struct {
	AppID, UserID uuid.UUID
	Roles         []string
}

// Validate checks the roles.
func (c SetRoles) Validate() error {
	_, err := org.ParseRoles(c.Roles)
	return err
}

type setRoles struct{ s *Service }

func (h setRoles) Handle(ctx context.Context, c SetRoles) ([]string, error) {
	roles, err := org.ParseRoles(c.Roles)
	if err != nil {
		return nil, err
	}
	a, err := h.s.Apps.Get(ctx, c.AppID)
	if err != nil {
		return nil, err
	}
	if err := h.s.inPool(ctx, a.PoolID(), c.UserID); err != nil {
		return nil, err
	}
	if admins := h.s.Admins; admins != nil && c.AppID == admins.AppID && !admins.administer(roles) {
		if err := admins.Keep(ctx, c.UserID); err != nil {
			return nil, err
		}
	}
	return roles, h.s.Orgs.SetAppRoles(ctx, c.AppID, c.UserID, roles)
}
