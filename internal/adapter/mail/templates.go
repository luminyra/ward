// Package mail renders ward's emails and stages them in the transactional
// outbox, whose relay sends them with github.com/luminyra/dove/smtp.
package mail

import (
	"bytes"
	"fmt"
	"strings"
	"text/template"
	"time"

	"github.com/luminyra/dove/smtp"
	"github.com/luminyra/ward/internal/application/accounts"
)

type layout struct {
	subject, body *template.Template
}

var layouts = map[accounts.Template]layout{
	accounts.VerifyEmailMail: parse("Confirm your email address for {{.AppName}}", `
Hello,

Please confirm your email address for {{.AppName}} by opening this link:

{{.Link}}

The link works once and expires in {{lifetime .LinkLifetime}}. If you did
not sign up, you can ignore this email.
`),
	accounts.AccountExistsMail: parse("Sign-up attempt for {{.AppName}}", `
Hello,

Someone tried to sign up for {{.AppName}} with this email address, or to
move another account to it. It already has an account.

If it was you, sign in instead, or reset your password if you forgot it.
If it was not you, you can ignore this email: your account is unchanged.
`),
	accounts.ResetPasswordMail: parse("Reset your {{.AppName}} password", `
Hello,

Open this link to choose a new password for {{.AppName}}:

{{.Link}}

The link works once and expires in {{lifetime .LinkLifetime}}. If you did
not ask for it, you can ignore this email: your password is unchanged.
`),
	accounts.PasswordChangedMail: parse("Your {{.AppName}} password was changed", `
Hello,

The password of your {{.AppName}} account was just changed, and your other
devices were signed out.

If you did not do this, reset your password right away.
`),
	accounts.ChangeEmailMail: parse("Confirm your new email address for {{.AppName}}", `
Hello,

Open this link to move your {{.AppName}} account to this email address:

{{.Link}}

The link works once and expires in {{lifetime .LinkLifetime}}. If you did
not ask for it, you can ignore this email: nothing changes.
`),
	accounts.EmailChangeRequestedMail: parse("Email change requested for {{.AppName}}", `
Hello,

Someone signed in to your {{.AppName}} account asked to move it to
{{.NewEmail}}. Nothing changes until that address is confirmed.

If it was not you, change your password right away: that cancels the request.
`),
	accounts.EmailChangedMail: parse("Your {{.AppName}} email address was changed", `
Hello,

Your {{.AppName}} account now signs in with {{.NewEmail}}. This address no
longer does.

If you did not do this, contact the people who run {{.AppName}} right away.
`),
	accounts.AccountDeletedMail: parse("Your {{.AppName}} account was deleted", `
Hello,

Your {{.AppName}} account was deleted at your request.
`),
}

func parse(subject, body string) layout {
	funcs := template.FuncMap{"lifetime": lifetime}
	return layout{
		subject: template.Must(template.New("subject").Parse(subject)),
		body:    template.Must(template.New("body").Funcs(funcs).Parse(strings.TrimPrefix(body, "\n"))),
	}
}

// lifetime writes d as a reader would, such as "24 hours" or "30 minutes".
func lifetime(d time.Duration) string {
	n, unit := int64(d/time.Minute), "minute"
	if d%time.Hour == 0 {
		n, unit = int64(d/time.Hour), "hour"
	}
	if n != 1 {
		unit += "s"
	}
	return fmt.Sprintf("%d %s", n, unit)
}

// render fills the template of m. Subjects drop line breaks, which an app
// name could otherwise smuggle into the headers.
func render(m accounts.Mail) (smtp.Mail, error) {
	l, ok := layouts[m.Template]
	if !ok {
		return smtp.Mail{}, fmt.Errorf("mail: unknown template %q", m.Template)
	}
	var subject, text bytes.Buffer
	if err := l.subject.Execute(&subject, m); err != nil {
		return smtp.Mail{}, err
	}
	if err := l.body.Execute(&text, m); err != nil {
		return smtp.Mail{}, err
	}
	return smtp.Mail{
		To:      m.To,
		Subject: strings.Join(strings.Fields(subject.String()), " "),
		Text:    text.String(),
	}, nil
}
