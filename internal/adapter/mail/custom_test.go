package mail

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/luminyra/veto"
	"github.com/luminyra/ward/internal/domain/app"
)

// Every template ward ships passes the check it holds apps' own to, and so
// works as a starting point.
func TestBuiltinsPassTheCheck(t *testing.T) {
	all := Layouts{}.Builtins()
	if len(all) != len(builtins) || !slices.IsSortedFunc(all, func(a, b app.MailTemplate) int { return strings.Compare(a.Name, b.Name) }) {
		t.Fatalf("got %d templates of %d, or out of order", len(all), len(builtins))
	}
	for _, template := range all {
		if err := (Layouts{}).Check(template); err != nil {
			t.Errorf("%s: %v", template.Name, err)
		}
	}
}

func TestCheck(t *testing.T) {
	good := app.MailTemplate{Name: "reset_password", Subject: "重置 {{.AppName}} 密码", Text: "{{.To}}:{{.Link}}\n{{.LinkHours}} 小时内有效。 {not} }}"}
	if err := (Layouts{}).Check(good); err != nil {
		t.Fatal(err)
	}
	changed := app.MailTemplate{Name: "email_changed", Subject: "s", Text: "now {{.NewEmail}}"}
	if err := (Layouts{}).Check(changed); err != nil {
		t.Fatal(err)
	}
	unknown := good
	unknown.Name = "newsletter"
	if err := (Layouts{}).Check(unknown); !errors.Is(err, app.ErrUnknownMailTemplate) {
		t.Fatalf("got %v", err)
	}
	for name, tc := range map[string]struct {
		email, subject, text string
		field, reason        string
	}{
		"no subject":        {"verify_email", " \n", "{{.Link}}", "subject", "REQUIRED"},
		"long subject":      {"verify_email", strings.Repeat("s", 201), "{{.Link}}", "subject", "TOO_LONG"},
		"no text":           {"password_changed", "s", "  ", "text", "REQUIRED"},
		"long text":         {"password_changed", "s", strings.Repeat("t", 10_001), "text", "TOO_LONG"},
		"no link":           {"verify_email", "s", "hello", "text", "MISSING_LINK"},
		"link in subject":   {"verify_email", "{{.Link}}", "{{.Link}}", "subject", "SECRET_IN_SUBJECT"},
		"code in subject":   {"verification_code", "{{.Code}}", "{{.Code}}", "subject", "SECRET_IN_SUBJECT"},
		"no code":           {"verification_code", "s", "hello", "text", "MISSING_CODE"},
		"unknown value":     {"verify_email", "s", "{{.Link}} {{.Password}}", "text", "UNKNOWN_PLACEHOLDER"},
		"an action":         {"verify_email", "s", "{{.Link}}{{range 9}}{{end}}", "text", "UNKNOWN_PLACEHOLDER"},
		"spaces":            {"verify_email", "{{ .AppName }}", "{{.Link}}", "subject", "UNKNOWN_PLACEHOLDER"},
		"nested":            {"verify_email", "{{.T{{.To}}o}}", "{{.Link}}", "subject", "UNKNOWN_PLACEHOLDER"},
		"link it lacks":     {"password_changed", "s", "{{.Link}}", "text", "UNKNOWN_PLACEHOLDER"},
		"address it lacks":  {"verify_email", "s", "{{.Link}}{{.NewEmail}}", "text", "UNKNOWN_PLACEHOLDER"},
		"lifetime, no link": {"password_changed", "s", "{{.LinkHours}}", "text", "UNKNOWN_PLACEHOLDER"},
	} {
		err := (Layouts{}).Check(app.MailTemplate{Name: tc.email, Subject: tc.subject, Text: tc.text})
		if ve, ok := errors.AsType[*veto.Error](err); !ok || len(ve.Violations) != 1 || ve.Violations[0].Field != tc.field || ve.Violations[0].Reason != tc.reason {
			t.Errorf("%s: got %v", name, err)
		}
	}
}
