package accounts

import (
	"context"
	"uuid"
)

// DeleteUser removes the user UserID of the app AppID's pool with their
// sessions for good, from every app of the pool.
type DeleteUser struct{ AppID, UserID uuid.UUID }

type deleteUser struct{ o *Operator }

func (h deleteUser) Handle(ctx context.Context, c DeleteUser) (struct{}, error) {
	o := h.o
	if _, err := o.Get(ctx, c.AppID, c.UserID); err != nil {
		return struct{}{}, err
	}
	if err := keepAdmin(ctx, o.Admins, c.UserID); err != nil {
		return struct{}{}, err
	}
	// The lock keeps a sign-in from adding a session that would go with the
	// user untold.
	if _, err := o.Users.Lock(ctx, c.UserID); err != nil {
		return struct{}{}, err
	}
	// The sessions go with the user; ending them first tells of it.
	if _, err := o.Sessions.EndAllOfDeleted(ctx, c.UserID, o.Clock.Now()); err != nil {
		return struct{}{}, err
	}
	return struct{}{}, o.Users.Delete(ctx, c.UserID)
}
