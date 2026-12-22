package access

import (
	"context"
	"slices"
	"uuid"

	"github.com/luminyra/ward/internal/domain/user"
)

// Holders reads who has roles in an app.
type Holders interface {
	// LockAppRoles returns the roles in the app of each of its users who may
	// sign in, and holds off other callers until the transaction ends.
	LockAppRoles(ctx context.Context, appID uuid.UUID) (map[uuid.UUID][]string, error)
}

// Keep fails with user.ErrLastAdmin if ward would have no administrator
// without the user. Call it in the transaction of the change that takes the
// user's role, account or sign-in away, before it locks anything else: the
// changes that ask then run one after another, so that two administrators
// cannot remove each other.
func (a Admins) Keep(ctx context.Context, userID uuid.UUID) error {
	held, err := a.Roles.AppRoles(ctx, a.AppID, userID)
	if err != nil || !a.administer(held) {
		return err
	}
	all, err := a.Holders.LockAppRoles(ctx, a.AppID)
	if err != nil || !a.administer(all[userID]) {
		return err
	}
	for id, roles := range all {
		if id != userID && a.administer(roles) {
			return nil
		}
	}
	return user.ErrLastAdmin
}

// administer reports whether one of the roles makes an administrator.
func (a Admins) administer(roles []string) bool {
	return slices.ContainsFunc(roles, func(role string) bool { return slices.Contains(a.Holding, role) })
}
