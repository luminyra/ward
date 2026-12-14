package mail

import (
	"strings"
	"testing"
	"time"

	"github.com/luminyra/dove/smtp"
	"github.com/luminyra/ward/internal/application/accounts"
	"github.com/luminyra/ward/internal/domain/app"
)

func TestRender(t *testing.T) {
	for template, builtin := range builtins {
		sent := accounts.Mail{Template: template, To: "ada@example.test", AppName: "Shop\r\nBcc: evil@example.test"}
		wantsLink := template == accounts.VerifyEmailMail || template == accounts.ResetPasswordMail || template == accounts.ChangeEmailMail
		if wantsLink {
			sent.Link, sent.LinkLifetime = "https://shop.example.com/x?token=abc", 24*time.Hour
		}
		wantsAddress := template == accounts.EmailChangeRequestedMail || template == accounts.EmailChangedMail
		if wantsAddress {
			sent.NewEmail = "countess@example.test"
		}
		if template == accounts.VerificationCodeMail {
			sent.Code, sent.CodeLifetime = "042917", 10*time.Minute
		}
		m := render(builtin, sent)
		// smtp checks what it stages: every template must pass.
		if _, err := smtp.Message(Topic, m); err != nil {
			t.Errorf("%s: %v", template, err)
		}
		if strings.ContainsAny(m.Subject, "\r\n") || !strings.Contains(m.Subject, "Shop Bcc") {
			t.Errorf("%s: subject %q kept a line break", template, m.Subject)
		}
		// Every placeholder the wording holds has a value.
		if strings.Contains(m.Subject+m.Text, "{{") {
			t.Errorf("%s: a placeholder is left:\n%s", template, m.Text)
		}
		if code := template == accounts.VerificationCodeMail; strings.Contains(m.Text, "042917") != code ||
			strings.Contains(m.Text, "expires in 10 minutes") != code {
			t.Errorf("%s: the code or its lifetime is wrongly present or missing:\n%s", template, m.Text)
		}
		if strings.Contains(m.Text, "countess@example.test") != wantsAddress {
			t.Errorf("%s: the new address is wrongly present or missing:\n%s", template, m.Text)
		}
		if strings.Contains(m.Text, "https://shop.example.com/x?token=abc") != wantsLink ||
			strings.Contains(m.Text, "expires in 24 hour") != wantsLink {
			t.Errorf("%s: the link or its lifetime is wrongly present or missing:\n%s", template, m.Text)
		}
	}
}

// A template saved when a subject might hold a link puts neither it nor a
// code where logs would record them.
func TestRenderKeepsSecretsOutOfSubjects(t *testing.T) {
	old := app.MailTemplate{Subject: "Open {{.Link}} or {{.Code}} now", Text: "{{.Link}} {{.Code}}"}
	m := render(old, accounts.Mail{To: "ada@example.test", Link: "https://x.example.com/?token=t", Code: "042917"})
	if m.Subject != "Open or now" || !strings.Contains(m.Text, "token=t") || !strings.Contains(m.Text, "042917") {
		t.Fatalf("got %q, %q", m.Subject, m.Text)
	}
}
