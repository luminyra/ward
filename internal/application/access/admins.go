package access

import (
	"context"
	"slices"
	"uuid"

	"github.com/luminyra/ward/internal/domain/session"
)

// Admins are the users who administer ward: those signed in to one app who
// hold one of its roles. The roles are read at each call, so taking one away
// takes effect at once rather than when the access token expires.
type Admins struct {
	Roles interface {
		AppRoles(ctx context.Context, appID, userID uuid.UUID) ([]string, error)
	}
	AppID   uuid.UUID
	Holding []string
}

// IsAdmin reports whether the signed-in user is one of them.
func (a Admins) IsAdmin(ctx context.Context, who session.Identity) (bool, error) {
	if who.AppID != a.AppID {
		return false, nil
	}
	held, err := a.Roles.AppRoles(ctx, who.AppID, who.UserID)
	if err != nil {
		return false, err
	}
	return slices.ContainsFunc(held, func(role string) bool { return slices.Contains(a.Holding, role) }), nil
}
