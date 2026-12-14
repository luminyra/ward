package mail

import (
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/luminyra/veto"
	"github.com/luminyra/ward/internal/application/accounts"
	"github.com/luminyra/ward/internal/domain/app"
)

// The bounds of an app's template.
const (
	maxSubject = 200
	maxText    = 10_000
)

// Layouts implements apps.Layouts: ward's emails and the rules for the
// templates that replace them.
type Layouts struct{}

// Builtins returns ward's templates by name.
func (Layouts) Builtins() []app.MailTemplate {
	all := make([]app.MailTemplate, 0, len(builtins))
	for _, name := range slices.Sorted(maps.Keys(builtins)) {
		t := builtins[name]
		t.Name = string(name)
		all = append(all, t)
	}
	return all
}

// Check refuses a template that holds anything but the placeholders of its
// email, or that leaves out the link the email is for. It reads which values
// an email has from ward's own wording of it.
func (Layouts) Check(t app.MailTemplate) error {
	builtin, ok := builtins[accounts.Template(t.Name)]
	if !ok {
		return app.ErrUnknownMailTemplate
	}
	sample := accounts.Mail{}
	if strings.Contains(builtin.Text, "{{.Link}}") {
		sample.Link, sample.LinkLifetime = "link", time.Hour
	}
	if strings.Contains(builtin.Text, "{{.Code}}") {
		sample.Code, sample.CodeLifetime = "code", time.Minute
	}
	if strings.Contains(builtin.Text, "{{.NewEmail}}") {
		sample.NewEmail = "address"
	}
	known := placeholders(sample)
	names := slices.Sorted(maps.Keys(known))
	clear := make(map[string]string, len(known))
	for _, name := range names {
		clear[name] = ""
	}
	onlyKnown := veto.NewRuleParams("UNKNOWN_PLACEHOLDER", "may hold no other {{ than "+strings.Join(names, ", "),
		map[string]any{"placeholders": names}, func(s string) bool {
			return !strings.Contains(replacer(clear).Replace(s), "{{")
		})
	text := []veto.Rule[string]{veto.Required[string], veto.MaxRunes(maxText), onlyKnown}
	if sample.Link != "" {
		text = append(text, veto.NewRule("MISSING_LINK", "must include {{.Link}}", func(s string) bool {
			return strings.Contains(s, "{{.Link}}")
		}))
	}
	if sample.Code != "" {
		text = append(text, veto.NewRule("MISSING_CODE", "must include {{.Code}}", func(s string) bool {
			return strings.Contains(s, "{{.Code}}")
		}))
	}
	// The server logs the subject of each email it sends.
	noSecret := veto.NewRule("SECRET_IN_SUBJECT", "must not hold {{.Link}} or {{.Code}}, since logs record subjects",
		func(s string) bool { return !strings.Contains(s, "{{.Link}}") && !strings.Contains(s, "{{.Code}}") })
	// Blank space alone would leave the email without a subject or a text.
	return veto.All(
		veto.Field("subject", strings.TrimSpace(t.Subject), veto.Required, veto.MaxRunes(maxSubject), onlyKnown, noSecret),
		veto.Field("text", strings.TrimSpace(t.Text), text...),
	)
}
