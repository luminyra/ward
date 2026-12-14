package mail

import (
	"strings"
	"testing"
	"time"

	"github.com/luminyra/dove/smtp"
	"github.com/luminyra/ward/internal/application/accounts"
)

func TestRender(t *testing.T) {
	for template := range layouts {
		m, err := render(accounts.Mail{Template: template, To: "ada@example.test", AppName: "Shop\r\nBcc: evil@example.test",
			Link: "https://shop.example.com/x?token=abc", LinkLifetime: time.Hour, NewEmail: "countess@example.test"})
		if err != nil {
			t.Fatal(err)
		}
		// smtp checks what it stages: every template must pass.
		if _, err := smtp.Message(Topic, m); err != nil {
			t.Errorf("%s: %v", template, err)
		}
		if strings.ContainsAny(m.Subject, "\r\n") || !strings.Contains(m.Subject, "Shop Bcc") {
			t.Errorf("%s: subject %q kept a line break", template, m.Subject)
		}
		if wants := template == accounts.EmailChangeRequestedMail || template == accounts.EmailChangedMail; strings.Contains(m.Text, "countess@example.test") != wants {
			t.Errorf("%s: the new address is wrongly present or missing:\n%s", template, m.Text)
		}
		wantsLink := template == accounts.VerifyEmailMail || template == accounts.ResetPasswordMail || template == accounts.ChangeEmailMail
		if strings.Contains(m.Text, "https://shop.example.com/x?token=abc") != wantsLink ||
			strings.Contains(m.Text, "expires in 1 hour.") != wantsLink {
			t.Errorf("%s: the link or its lifetime is wrongly present or missing:\n%s", template, m.Text)
		}
	}
	if _, err := render(accounts.Mail{Template: "nope"}); err == nil {
		t.Fatal("an unknown template rendered")
	}
}

func TestLifetime(t *testing.T) {
	for d, want := range map[time.Duration]string{
		time.Hour: "1 hour", 24 * time.Hour: "24 hours", 30 * time.Minute: "30 minutes", time.Minute: "1 minute", 90 * time.Minute: "90 minutes",
	} {
		if got := lifetime(d); got != want {
			t.Errorf("lifetime(%v) = %q, want %q", d, got, want)
		}
	}
}
