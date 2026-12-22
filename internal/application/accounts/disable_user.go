package accounts

import (
	"context"
	"uuid"

	"github.com/luminyra/ward/internal/domain/activity"
	"github.com/luminyra/ward/internal/domain/session"
	"github.com/luminyra/ward/internal/domain/user"
)

// DisableUser stops the user UserID of the app AppID's pool signing in,
// ends their sessions and voids their mailed links.
type DisableUser struct{ AppID, UserID uuid.UUID }

type disableUser struct{ o *Operator }

func (h disableUser) Handle(ctx context.Context, c DisableUser) (*user.User, error) {
	o := h.o
	if _, err := o.Get(ctx, c.AppID, c.UserID); err != nil {
		return nil, err
	}
	if err := keepAdmin(ctx, o.Admins, c.UserID); err != nil {
		return nil, err
	}
	return o.change(ctx, c.AppID, c.UserID, func(ctx context.Context, u *user.User) error {
		u.Disable()
		if err := o.record(ctx, c.UserID, activity.Disabled); err != nil {
			return err
		}
		return revoke(ctx, o.Sessions, o.Tokens, o.Pending, c.UserID, uuid.UUID{}, o.Clock.Now(), session.UserDisabled)
	})
}

// EnableUser lets the disabled user UserID of the app AppID's pool sign in
// again.
type EnableUser struct{ AppID, UserID uuid.UUID }

type enableUser struct{ o *Operator }

func (h enableUser) Handle(ctx context.Context, c EnableUser) (*user.User, error) {
	return h.o.change(ctx, c.AppID, c.UserID, func(ctx context.Context, u *user.User) error {
		u.Enable()
		return h.o.record(ctx, c.UserID, activity.Enabled)
	})
}
