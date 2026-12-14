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
	if len(all) != len(layouts) || !slices.IsSortedFunc(all, func(a, b app.MailTemplate) int { return strings.Compare(a.Name, b.Name) }) {
		t.Fatalf("got %d templates of %d, or out of order", len(all), len(layouts))
	}
	for _, template := range all {
		if err := (Layouts{}).Check(template); err != nil {
			t.Errorf("%s: %v", template.Name, err)
		}
	}
}

func TestCheck(t *testing.T) {
	good := app.MailTemplate{Name: "reset_password", Subject: "重置 {{.AppName}} 密码", Text: "{{.Link}}\n{{.LinkLifetime.Minutes}} 分钟内有效。"}
	if err := (Layouts{}).Check(good); err != nil {
		t.Fatal(err)
	}
	if err := (Layouts{}).Check(app.MailTemplate{Name: "password_changed", Subject: "s", Text: "no link needed"}); err != nil {
		t.Fatal(err)
	}
	// Values, choices, comparisons and lifetime are all allowed.
	rich := good
	rich.Text = `{{/* note */}}{{if and .NewEmail (not (eq .To "x" $.AppName)) (gt (len .To) 1) true}}{{with .To}}{{.}}{{else}}-{{end}}{{else if ne .To nil}}{{end}}
{{.Link}} {{lifetime .LinkLifetime}} {{(.LinkLifetime).Hours}} {{.LinkLifetime | lifetime}}`
	if err := (Layouts{}).Check(rich); err != nil {
		t.Fatal(err)
	}
	unknown := good
	unknown.Name = "newsletter"
	if err := (Layouts{}).Check(unknown); !errors.Is(err, app.ErrUnknownMailTemplate) {
		t.Fatalf("got %v", err)
	}
	for name, tc := range map[string]struct {
		subject, text string
		field, reason string
	}{
		"no subject":      {"", "{{.Link}}", "subject", "REQUIRED"},
		"long subject":    {strings.Repeat("s", 201), "{{.Link}}", "subject", "TOO_LONG"},
		"no text":         {"s", "", "text", "REQUIRED"},
		"bad subject":     {"{{.AppName", "{{.Link}}", "subject", "INVALID_TEMPLATE"},
		"unknown subject": {"{{.Nope}}", "{{.Link}}", "subject", "INVALID_TEMPLATE"},
		"bad text":        {"s", "{{end}}", "text", "INVALID_TEMPLATE"},
		"unknown field":   {"s", "{{.Link}} {{.Password}}", "text", "INVALID_TEMPLATE"},
		"unknown func":    {"s", "{{.Link}} {{env}}", "text", "INVALID_TEMPLATE"},
		"huge output":     {"s", "{{.Link}}" + strings.Repeat("{{.}}", 1500), "text", "INVALID_TEMPLATE"},
		"doubling":        {"s", `{{.Link}}{{$a := "0123456789"}}{{$a = print $a $a}}`, "text", "INVALID_TEMPLATE"},
		"variable":        {"s", "{{.Link}}{{if $a := .To}}{{end}}", "text", "INVALID_TEMPLATE"},
		"assignment":      {"s", "{{.Link}}{{$ = .To}}", "text", "INVALID_TEMPLATE"},
		"wide print":      {"s", `{{.Link}}{{with printf "%1000000s" ""}}{{end}}`, "text", "INVALID_TEMPLATE"},
		"nested print":    {"s", "{{.Link}}{{with (print . .)}}{{end}}", "text", "INVALID_TEMPLATE"},
		"escaping":        {"s", "{{.Link}}{{.To | js | js}}", "text", "INVALID_TEMPLATE"},
		"escaping inside": {"s", "{{if eq (urlquery .To) .To}}{{end}}{{.Link}}", "text", "INVALID_TEMPLATE"},
		"loop":            {"s", "{{.Link}}{{range 100000000000}}{{end}}", "text", "INVALID_TEMPLATE"},
		"loop in else":    {"{{if .Link}}{{else}}{{range 9}}{{end}}{{end}}", "{{.Link}}", "subject", "INVALID_TEMPLATE"},
		"recursion":       {"s", `{{define "x"}}{{template "x"}}{{end}}{{with .Link}}{{template "x"}}{{end}}`, "text", "INVALID_TEMPLATE"},
		"no link":         {"s", "hello", "text", "MISSING_LINK"},
	} {
		err := (Layouts{}).Check(app.MailTemplate{Name: "verify_email", Subject: tc.subject, Text: tc.text})
		var ve *veto.Error
		if !errors.As(err, &ve) || len(ve.Violations) != 1 || ve.Violations[0].Field != tc.field || ve.Violations[0].Reason != tc.reason {
			t.Errorf("%s: got %v", name, err)
		}
	}
}
