package accounts

import (
	"context"
	"errors"
	"uuid"

	"github.com/luminyra/ward/internal/domain/app"
	"github.com/luminyra/ward/internal/domain/user"
)

// GiveUsername gives the user UserID of the app AppID's pool, who was there
// before the pool gave usernames, one as user.GiveUsername does.
type GiveUsername struct{ AppID, UserID uuid.UUID }

type giveUsername struct{ o *Operator }

func (h giveUsername) Handle(ctx context.Context, c GiveUsername) (struct{}, error) {
	a, err := h.o.Apps.Get(ctx, c.AppID)
	if err == nil {
		err = h.o.Users.Update(ctx, c.UserID, func(u *user.User) error {
			return user.GiveUsername(ctx, h.o.Users, u, a.UsernamePolicy())
		})
	}
	// Either may be gone since housekeeping read them.
	if errors.Is(err, app.ErrNotFound) || errors.Is(err, user.ErrNotFound) {
		err = nil
	}
	return struct{}{}, err
}
