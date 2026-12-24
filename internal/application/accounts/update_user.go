package accounts

import (
	"context"
	"uuid"

	"github.com/luminyra/ward/internal/domain/user"
)

// UpdateUser changes what the user UserID of the app AppID's pool goes by.
type UpdateUser struct {
	AppID, UserID uuid.UUID
	Change        ProfileChange
}

type updateUser struct{ o *Operator }

func (h updateUser) Handle(ctx context.Context, c UpdateUser) (*user.User, error) {
	return h.o.change(ctx, c.AppID, c.UserID, func(_ context.Context, u *user.User) error { return c.Change.apply(u) })
}
