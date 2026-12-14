package accounts

import (
	"context"

	"github.com/luminyra/veto"
	"github.com/luminyra/ward/internal/application/codes"
	"github.com/luminyra/ward/internal/domain/activity"
	"github.com/luminyra/ward/internal/domain/app"
	"github.com/luminyra/ward/internal/domain/challenge"
	"github.com/luminyra/ward/internal/domain/session"
	"github.com/luminyra/ward/internal/domain/user"
)

// PhoneChange asks to give the account a number.
type PhoneChange struct {
	Phone    string
	Password string
}

// ChangePhone texts a code to the new number, which ConfirmPhoneChange takes.
// The caller confirms it as for SetUsername. It fails with
// app.ErrMethodDisabled when the app does not sign in by code, so that no app
// texts that has no use for it, with user.ErrEmailUnverified as
// user.User.EmailUnproven describes, and with codes.ErrNoTexts.
func (s *Service) ChangePhone(ctx context.Context, who session.Identity, c PhoneChange) (codes.Sent, error) {
	u, err := s.Users.Get(ctx, who.UserID)
	if err != nil {
		return codes.Sent{}, err
	}
	phone, phoneErr := user.ParsePhone(c.Phone)
	if phoneErr == nil && u.PhoneVerified() {
		phoneErr = veto.Field("phone", phone.String(), veto.NewRule("SAME_PHONE", "must differ from the current number",
			func(number string) bool { return number != u.Phone() }))
	}
	if err := veto.All(phoneErr, passwordGiven(u, "password", c.Password)); err != nil {
		return codes.Sent{}, err
	}
	a, err := s.Apps.Get(ctx, who.AppID)
	if err != nil {
		return codes.Sent{}, err
	}
	if !a.SignsIn(app.Code) {
		return codes.Sent{}, app.ErrMethodDisabled
	}
	if u.EmailUnproven() {
		return codes.Sent{}, user.ErrEmailUnverified
	}
	if err := s.confirm(ctx, who, u, c.Password); err != nil {
		return codes.Sent{}, err
	}
	// A number that another account has gets the code too: only whoever
	// receives it learns that it is taken.
	return s.Codes.Send(ctx, codes.Request{App: a, Purpose: challenge.ChangePhone, To: phone, UserID: u.ID()})
}

// ConfirmPhoneChange gives the account the number that the code was texted
// to, which proves it, and tells the account's address and former number. It
// fails with challenge.ErrInvalidCode, with user.ErrEmailUnverified, and with
// user.ErrPhoneTaken when another account of the pool has the number.
func (s *Service) ConfirmPhoneChange(ctx context.Context, who session.Identity, challengeID, code string) (*user.User, error) {
	if err := veto.All(
		veto.Field("challenge_id", challengeID, veto.Required),
		veto.Field("code", code, veto.Required),
	); err != nil {
		return nil, err
	}
	a, err := s.Apps.Get(ctx, who.AppID)
	if err != nil {
		return nil, err
	}
	used, err := s.Codes.Check(ctx, a, challengeID, challenge.ChangePhone, code)
	if err != nil {
		return nil, err
	}
	if used.UserID() != who.UserID {
		return nil, challenge.ErrInvalidCode
	}
	u, err := s.Users.Get(ctx, who.UserID)
	if err != nil {
		return nil, err
	}
	var changed *user.User
	err = s.confirmed(ctx, who, u, func(ctx context.Context, current *user.User) error {
		former, had := current.Claim(user.PhoneKind)
		err := s.Users.Update(ctx, current.ID(), func(u *user.User) error {
			changed = u
			return u.ChangePhone(used.To(), s.Clock.Now())
		})
		if err != nil {
			return err
		}
		if err := s.record(ctx, current.ID(), activity.PhoneChanged); err != nil {
			return err
		}
		if had && former.VerifiedAt != nil && former.Key() != used.To().Key() {
			if err := s.Codes.NotifyPhoneChanged(ctx, a, former.Identifier); err != nil {
				return err
			}
		}
		return s.notify(ctx, a, PhoneChangedMail, current.Email())
	})
	if err != nil {
		return nil, err
	}
	return changed, nil
}
