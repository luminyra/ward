package port

import (
	"context"
	"time"
	"uuid"
)

// Sessions ends the sessions of a user whose password changed.
type Sessions interface {
	EndAllOfUser(ctx context.Context, userID uuid.UUID, now time.Time) error
}
