package accounts

import (
	"context"
	"uuid"

	"github.com/luminyra/ward/internal/domain/activity"
	"github.com/luminyra/ward/internal/domain/session"
	"github.com/luminyra/ward/internal/domain/user"
)

// SetPassword stores Hash as the password of the user UserID of the app
// AppID's pool, as Operator.SetPassword says.
type SetPassword struct {
	AppID, UserID uuid.UUID
	Hash          string
	// Temporary has the user choose their own at the next sign-in with it.
	Temporary bool
}

type setPassword struct{ o *Operator }

func (h setPassword) Handle(ctx context.Context, c SetPassword) (*user.User, error) {
	o := h.o
	a, err := o.Apps.Get(ctx, c.AppID)
	if err != nil {
		return nil, err
	}
	return o.change(ctx, c.AppID, c.UserID, func(ctx context.Context, u *user.User) error {
		if err := u.ChangePassword(c.Hash); err != nil {
			return err
		}
		if c.Temporary {
			u.MakePasswordTemporary()
		}
		if err := revoke(ctx, o.Sessions, o.Tokens, o.Pending, c.UserID, uuid.UUID{}, o.Clock.Now(), session.PasswordReset); err != nil {
			return err
		}
		if err := o.record(ctx, c.UserID, activity.PasswordReset); err != nil {
			return err
		}
		if u.Email().IsZero() {
			return nil
		}
		return o.Mailer.Send(ctx, notice(a, PasswordChangedMail, u.Email()))
	})
}
