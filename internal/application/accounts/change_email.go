package accounts

import (
	"context"
	"errors"
	"strings"
	"uuid"

	"github.com/luminyra/veto"
	"github.com/luminyra/ward/internal/domain/activity"
	"github.com/luminyra/ward/internal/domain/app"
	"github.com/luminyra/ward/internal/domain/session"
	"github.com/luminyra/ward/internal/domain/user"
)

// EmailChange moves a signed-in user's account to another address.
type EmailChange struct {
	NewEmail string
	Password string
}

// ChangeEmail mails a confirmation link to the new address and a notice to
// the current one; ConfirmEmailChange then moves the account. It fails with
// app.ErrNoEmailChange when the app has no page for the link, and with
// user.ErrWrongPassword. A new address that has an account is answered the
// same way, and its owner is told instead.
func (s *Service) ChangeEmail(ctx context.Context, who session.Identity, c EmailChange) error {
	u, err := s.Users.Get(ctx, who.UserID)
	if err != nil {
		return err
	}
	a, err := s.Apps.Get(ctx, who.AppID)
	if err != nil {
		return err
	}
	if a.EmailLinks().ChangeEmail == "" {
		return app.ErrNoEmailChange
	}
	email, emailErr := user.ParseEmail(c.NewEmail)
	if emailErr == nil && strings.EqualFold(email.String(), u.Email().String()) {
		emailErr = veto.Field("new_email", email.String(), func(string) error {
			return veto.Fail("UNCHANGED", "must differ from the current address")
		})
	}
	if err := veto.All(emailErr, veto.Field("password", c.Password, veto.Required)); err != nil {
		return err
	}
	if err := s.Throttle.Allow(ctx, who.AppID, email); err != nil {
		return err
	}
	if err := s.checkPassword(ctx, u, c.Password); err != nil {
		return err
	}
	return s.confirmed(ctx, who, u, func(ctx context.Context, current *user.User) error {
		_, err := s.Users.FindByEmail(ctx, who.AppID, email)
		taken := err == nil
		if !taken && !errors.Is(err, user.ErrNotFound) {
			return err
		}
		// The token replaces the user's earlier one even when its link is
		// not sent: an earlier link that kept working would tell that the
		// new address has an account.
		t, plain := user.IssueEmailChangeToken(current.ID(), email, s.Clock.Now())
		if err := s.Tokens.Replace(ctx, t); err != nil {
			return err
		}
		mail := Mail{Template: AccountExistsMail, To: email.String(), AppID: a.ID(), AppName: a.Name()}
		if !taken {
			mail = linkMail(a, t, plain, email)
		}
		if err := s.Mailer.Send(ctx, mail); err != nil {
			return err
		}
		if err := s.record(ctx, current.ID(), activity.EmailChangeRequested); err != nil {
			return err
		}
		return s.Mailer.Send(ctx, Mail{
			Template: EmailChangeRequestedMail, To: current.Email().String(), AppID: a.ID(), AppName: a.Name(), NewEmail: email.String(),
		})
	})
}

// ConfirmEmailChange moves the account to the address whose mailed link
// carried the token, which proves the address, voids the user's other links
// and tells the former address. It fails with user.ErrInvalidLinkToken for
// a token that is not valid, whose account is disabled, or whose address
// another account has taken meanwhile.
func (s *Service) ConfirmEmailChange(ctx context.Context, appID uuid.UUID, token string) error {
	err := s.Tx.Tx(ctx, func(ctx context.Context) error {
		u, t, err := s.redeem(ctx, appID, token, user.ChangeEmail)
		if err != nil {
			return err
		}
		if !u.CanSignIn() {
			return user.ErrInvalidLinkToken
		}
		former := u.Email()
		err = s.Users.Update(ctx, u.ID(), func(u *user.User) error {
			u.ChangeEmail(t.NewEmail(), s.Clock.Now())
			return nil
		})
		if err != nil {
			return err
		}
		if err := s.Tokens.DeleteAllOfUser(ctx, u.ID()); err != nil {
			return err
		}
		if err := s.record(ctx, u.ID(), activity.EmailChanged); err != nil {
			return err
		}
		a, err := s.Apps.Get(ctx, appID)
		if err != nil {
			return err
		}
		return s.Mailer.Send(ctx, Mail{
			Template: EmailChangedMail, To: former.String(), AppID: a.ID(), AppName: a.Name(), NewEmail: t.NewEmail().String(),
		})
	})
	if errors.Is(err, user.ErrEmailTaken) {
		return user.ErrInvalidLinkToken
	}
	return err
}
