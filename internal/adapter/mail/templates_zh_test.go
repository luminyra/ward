package mail

import (
	"maps"
	"regexp"
	"slices"
	"testing"

	"github.com/luminyra/dove/smtp"
	"github.com/luminyra/ward/internal/application/accounts"
	"github.com/luminyra/ward/internal/domain/app"
)

// Every language has every email, with the values that the English one has.
func TestTranslatedEmails(t *testing.T) {
	placeholder := regexp.MustCompile(`\{\{[^}]*\}\}`)
	used := func(m app.MailTemplate) []string {
		found := placeholder.FindAllString(m.Subject+m.Text, -1)
		slices.Sort(found)
		return slices.Compact(found)
	}
	for language, emails := range translated {
		if !slices.Equal(slices.Sorted(maps.Keys(emails)), slices.Sorted(maps.Keys(builtins))) {
			t.Errorf("%s: has %v", language, slices.Sorted(maps.Keys(emails)))
		}
		for name, email := range emails {
			if !slices.Equal(used(email), used(builtins[name])) {
				t.Errorf("%s %s: holds %v, want %v", language, name, used(email), used(builtins[name]))
			}
			sent := render(email, accounts.Mail{To: "ada@example.test", AppName: "Shop", Link: "https://shop.example.com/x", NewEmail: "b@example.test"})
			if _, err := smtp.Message(Topic, sent); err != nil {
				t.Errorf("%s %s: %v", language, name, err)
			}
		}
	}
}

func TestBuiltinFor(t *testing.T) {
	zh, _ := builtinFor("zh-CN", accounts.ResetPasswordMail)
	if zh != translated["zh-CN"][accounts.ResetPasswordMail] {
		t.Errorf("zh-CN: got %q", zh.Subject)
	}
	for _, language := range []string{"", "en", "fr"} {
		if got, ok := builtinFor(language, accounts.ResetPasswordMail); !ok || got != builtins[accounts.ResetPasswordMail] {
			t.Errorf("%q: got %q", language, got.Subject)
		}
	}
	if _, ok := builtinFor("zh-CN", "nope"); ok {
		t.Error("an unknown email was found")
	}
}
