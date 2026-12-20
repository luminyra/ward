package accounts

import (
	"context"
	"errors"
	"uuid"

	"github.com/luminyra/ward/internal/domain/activity"
	"github.com/luminyra/ward/internal/domain/factor"
	"github.com/luminyra/ward/internal/domain/user"
)

// ResetFactors turns off the second factor of the user UserID of the app
// AppID's pool, removes their passkeys and disconnects their providers, as
// Operator.ResetFactors says.
type ResetFactors struct{ AppID, UserID uuid.UUID }

type resetFactors struct{ o *Operator }

func (h resetFactors) Handle(ctx context.Context, c ResetFactors) (*user.User, error) {
	o, userID := h.o, c.UserID
	a, err := o.Apps.Get(ctx, c.AppID)
	if err != nil {
		return nil, err
	}
	return o.change(ctx, c.AppID, userID, func(ctx context.Context, u *user.User) error {
		var removed []Template
		switch err := o.Factors.Remove(ctx, userID); {
		case err == nil:
			removed = append(removed, TwoFactorDisabledMail)
		case !errors.Is(err, factor.ErrNotEnrolled):
			return err
		}
		n, err := o.Passkeys.DeleteAllOfUser(ctx, userID)
		if err != nil {
			return err
		}
		if n > 0 {
			removed = append(removed, PasskeyRemovedMail)
		}
		linked, err := o.Identities.DeleteAllOfUser(ctx, userID)
		if err != nil {
			return err
		}
		if linked > 0 {
			removed = append(removed, IdentityRemovedMail)
		}
		if len(removed) == 0 {
			return nil
		}
		if err := o.record(ctx, userID, activity.FactorsReset); err != nil {
			return err
		}
		if u.Email().IsZero() {
			return nil
		}
		for _, template := range removed {
			if err := o.Mailer.Send(ctx, notice(a, template, u.Email())); err != nil {
				return err
			}
		}
		return nil
	})
}
