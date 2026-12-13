// Package mail renders ward's emails and stages them in the transactional
// outbox, whose relay sends them with github.com/luminyra/dove/smtp.
package mail

import (
	"bytes"
	"fmt"
	"strings"
	"text/template"

	"github.com/luminyra/dove/smtp"
	"github.com/luminyra/ward/internal/application/user/command"
)

type layout struct {
	subject string
	body    *template.Template
}

var layouts = map[command.Template]layout{
	command.VerifyEmailMail: {"Confirm your email address for {{.AppName}}", body(`
Hello,

Please confirm your email address for {{.AppName}} by opening this link:

{{.Link}}

The link works once and expires in 24 hours. If you did not sign up, you
can ignore this email.
`)},
	command.AccountExistsMail: {"Sign-up attempt for {{.AppName}}", body(`
Hello,

Someone tried to sign up for {{.AppName}} with this email address, which
already has an account.

If it was you, sign in instead, or reset your password if you forgot it.
If it was not you, you can ignore this email: your account is unchanged.
`)},
	command.ResetPasswordMail: {"Reset your {{.AppName}} password", body(`
Hello,

Open this link to choose a new password for {{.AppName}}:

{{.Link}}

The link works once and expires in 1 hour. If you did not ask for it, you
can ignore this email: your password is unchanged.
`)},
	command.PasswordChangedMail: {"Your {{.AppName}} password was changed", body(`
Hello,

The password of your {{.AppName}} account was just reset, and every device
was signed out.

If you did not do this, reset your password again right away.
`)},
}

func body(text string) *template.Template {
	return template.Must(template.New("").Parse(strings.TrimPrefix(text, "\n")))
}

// render fills the template of m. Subjects drop line breaks, which an app
// name could otherwise smuggle into the headers.
func render(m command.Mail) (smtp.Mail, error) {
	l, ok := layouts[m.Template]
	if !ok {
		return smtp.Mail{}, fmt.Errorf("mail: unknown template %q", m.Template)
	}
	var subject, text bytes.Buffer
	if err := template.Must(template.New("").Parse(l.subject)).Execute(&subject, m); err != nil {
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
