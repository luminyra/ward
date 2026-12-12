package command

import (
	"context"

	"github.com/luminyra/ward/internal/application/user/port"
	"github.com/luminyra/ward/internal/domain/app"
	"github.com/luminyra/ward/internal/domain/user"
	"github.com/luminyra/ward/internal/pkg/clock"
)

// Mailing bundles the dependencies of the use cases that mail users.
type Mailing struct {
	Apps   app.Repository
	Tokens user.TokenRepository
	Mailer port.Mailer
	Tx     port.Transactor
	Clock  clock.Clock
}

var tokenMail = map[user.Purpose]port.Template{
	user.VerifyEmail:   port.VerifyEmailMail,
	user.ResetPassword: port.ResetPasswordMail,
}

func pageFor(a *app.App, purpose user.Purpose) app.Link {
	if purpose == user.ResetPassword {
		return a.EmailLinks().ResetPassword
	}
	return a.EmailLinks().VerifyEmail
}

// sendToken issues a token for purpose and mails a link with it. It does
// nothing when the app has not set the page the link would open. Call it
// inside a transaction.
func (m Mailing) sendToken(ctx context.Context, a *app.App, u *user.User, purpose user.Purpose) error {
	page := pageFor(a, purpose)
	if page == "" {
		return nil
	}
	t, plain := user.IssueToken(u.ID(), purpose, m.Clock.Now())
	if err := m.Tokens.Replace(ctx, t); err != nil {
		return err
	}
	return m.Mailer.Send(ctx, port.Mail{
		Template: tokenMail[purpose], To: u.Email().String(), AppName: a.Name(), Link: page.With(plain),
	})
}
