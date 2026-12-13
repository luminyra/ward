package mail

import (
	"strings"
	"testing"

	"github.com/luminyra/ward/internal/application/user/command"
)

func TestRender(t *testing.T) {
	for template := range layouts {
		m, err := render(command.Mail{Template: template, To: "ada@example.test", AppName: "Shop\r\nBcc: evil@example.test", Link: "https://shop.example.com/x?token=abc"})
		if err != nil {
			t.Fatal(err)
		}
		if strings.ContainsAny(m.Subject, "\r\n") || !strings.Contains(m.Subject, "Shop Bcc") {
			t.Errorf("%s: subject %q kept a line break", template, m.Subject)
		}
		wantsLink := template == command.VerifyEmailMail || template == command.ResetPasswordMail
		if strings.Contains(m.Text, "https://shop.example.com/x?token=abc") != wantsLink {
			t.Errorf("%s: the link is wrongly present or missing", template)
		}
	}
	if _, err := render(command.Mail{Template: "nope"}); err == nil {
		t.Fatal("an unknown template rendered")
	}
}
