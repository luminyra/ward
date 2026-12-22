package accounts

import (
	"context"
	"uuid"
)

// Administrators knows who administers ward; see access.Admins.
type Administrators interface {
	// Keep fails with user.ErrLastAdmin if ward would have no administrator
	// without the user. It runs in the change's transaction, before the
	// change locks anything.
	Keep(ctx context.Context, userID uuid.UUID) error
}

// keepAdmin is Keep of admins, if there are any.
func keepAdmin(ctx context.Context, admins Administrators, userID uuid.UUID) error {
	if admins == nil {
		return nil
	}
	return admins.Keep(ctx, userID)
}
