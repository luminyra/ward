// Package mail renders ward's emails and stages them in the transactional
// outbox, whose relay sends them with github.com/luminyra/dove/smtp.
package mail

import (
	"strconv"
	"strings"

	"github.com/luminyra/dove/smtp"
	"github.com/luminyra/ward/internal/application/accounts"
	"github.com/luminyra/ward/internal/domain/app"
)

// builtinFor returns ward's email of the name in the language, or in English
// when ward has not written it in that language.
func builtinFor(language string, name accounts.Template) (app.MailTemplate, bool) {
	if t, ok := translated[language][name]; ok {
		return t, true
	}
	t, ok := builtins[name]
	return t, ok
}

// builtins are ward's emails in English, written as an app writes its own.
var builtins = map[accounts.Template]app.MailTemplate{
	accounts.VerifyEmailMail: {Subject: "Confirm your email address for {{.AppName}}", Text: `Hello,

Please confirm your email address for {{.AppName}} by opening this link:

{{.Link}}

The link works once and expires in {{.LinkHours}} hours. If you did not
sign up, you can ignore this email.
`},
	accounts.AccountExistsMail: {Subject: "Sign-up attempt for {{.AppName}}", Text: `Hello,

Someone tried to sign up for {{.AppName}} with this email address, or to
move another account to it. It already has an account.

If it was you, sign in instead, or reset your password if you forgot it.
If it was not you, you can ignore this email: your account is unchanged.
`},
	accounts.ResetPasswordMail: {Subject: "Reset your {{.AppName}} password", Text: `Hello,

Open this link to choose a new password for {{.AppName}}:

{{.Link}}

The link works once and expires in {{.LinkHours}} hour. If you did not ask
for it, you can ignore this email: your password is unchanged.
`},
	accounts.PasswordChangedMail: {Subject: "Your {{.AppName}} password was changed", Text: `Hello,

The password of your {{.AppName}} account was just changed, and your other
devices were signed out.

If you did not do this, reset your password right away.
`},
	accounts.ChangeEmailMail: {Subject: "Confirm your new email address for {{.AppName}}", Text: `Hello,

Open this link to move your {{.AppName}} account to this email address:

{{.Link}}

The link works once and expires in {{.LinkHours}} hours. If you did not ask
for it, you can ignore this email: nothing changes.
`},
	accounts.EmailChangeRequestedMail: {Subject: "Email change requested for {{.AppName}}", Text: `Hello,

Someone signed in to your {{.AppName}} account asked to move it to
{{.NewEmail}}. Nothing changes until that address is confirmed.

If it was not you, change your password right away: that cancels the request.
`},
	accounts.EmailChangedMail: {Subject: "Your {{.AppName}} email address was changed", Text: `Hello,

Your {{.AppName}} account now signs in with {{.NewEmail}}. This address no
longer does.

If you did not do this, contact the people who run {{.AppName}} right away.
`},
	accounts.VerificationCodeMail: {Subject: "Your {{.AppName}} code", Text: `Hello,

Enter this code in {{.AppName}} to continue:

{{.Code}}

The code works once and expires in {{.CodeMinutes}} minutes. If you did not
ask for it, you can ignore this email.
`},
	accounts.PhoneChangedMail: {Subject: "The phone number of your {{.AppName}} account changed", Text: `Hello,

The phone number that signs in to your {{.AppName}} account was just changed.
If you did not do this, sign in, set your number back and change your
password.
`},
	accounts.TwoFactorEnabledMail: {Subject: "Two-factor authentication is on for {{.AppName}}", Text: `Hello,

Signing in to your {{.AppName}} account now also asks for a code from your
authenticator app. If you did not do this, change your password and contact
support.
`},
	accounts.TwoFactorDisabledMail: {Subject: "Two-factor authentication is off for {{.AppName}}", Text: `Hello,

Signing in to your {{.AppName}} account no longer asks for a code from your
authenticator app. If you did not do this, change your password and turn it
on again.
`},
	accounts.PasskeyAddedMail: {Subject: "A passkey was added to your {{.AppName}} account", Text: `Hello,

A passkey was added to your {{.AppName}} account, and it now signs in to it. If
you did not do this, remove it, change your password and contact support.
`},
	accounts.PasskeyRemovedMail: {Subject: "A passkey was removed from your {{.AppName}} account", Text: `Hello,

A passkey was removed from your {{.AppName}} account and no longer signs in to
it. If you did not do this, change your password and contact support.
`},
	accounts.IdentityLinkedMail: {Subject: "Another sign-in was connected to your {{.AppName}} account", Text: `Hello,

An account at another service was connected to your {{.AppName}} account, and it
now signs in to it. If you did not do this, disconnect it, change your password
and contact support.
`},
	accounts.IdentityRemovedMail: {Subject: "A sign-in was disconnected from your {{.AppName}} account", Text: `Hello,

An account at another service was disconnected from your {{.AppName}} account
and no longer signs in to it. If you did not do this, change your password and
contact support.
`},
	accounts.AccountDeletedMail: {Subject: "Your {{.AppName}} account was deleted", Text: `Hello,

Your {{.AppName}} account was deleted at your request.
`},
}

// placeholders are what a template of m's email may hold, with what each
// stands for in m.
func placeholders(m accounts.Mail) map[string]string {
	p := map[string]string{"{{.AppName}}": m.AppName, "{{.To}}": m.To}
	if m.Link != "" {
		p["{{.Link}}"] = m.Link
		p["{{.LinkHours}}"] = strconv.FormatFloat(m.LinkLifetime.Hours(), 'f', -1, 64)
	}
	if m.Code != "" {
		p["{{.Code}}"] = m.Code
		p["{{.CodeMinutes}}"] = strconv.Itoa(int(m.CodeLifetime.Minutes()))
	}
	if m.NewEmail != "" {
		p["{{.NewEmail}}"] = m.NewEmail
	}
	return p
}

func replacer(values map[string]string) *strings.Replacer {
	pairs := make([]string, 0, 2*len(values))
	for placeholder, value := range values {
		pairs = append(pairs, placeholder, value)
	}
	return strings.NewReplacer(pairs...)
}

// render fills t with m's values. The subject drops line breaks, which an
// app name could otherwise smuggle into the headers, and carries no link or
// code, which logs would record: a template saved before that was refused
// may still hold them.
func render(t app.MailTemplate, m accounts.Mail) smtp.Mail {
	values := replacer(placeholders(m))
	t.Subject = strings.NewReplacer("{{.Link}}", "", "{{.Code}}", "").Replace(t.Subject)
	return smtp.Mail{
		To:      m.To,
		Subject: strings.Join(strings.Fields(values.Replace(t.Subject)), " "),
		Text:    values.Replace(t.Text),
	}
}
