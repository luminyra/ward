package mail

import (
	"bytes"
	"errors"
	"slices"
	"strings"
	ast "text/template/parse"
	"time"

	"github.com/luminyra/dove/smtp"
	"github.com/luminyra/veto"
	"github.com/luminyra/ward/internal/application/accounts"
	"github.com/luminyra/ward/internal/domain/app"
)

// The bounds of an app's template, and of what one may produce.
const (
	maxSubject  = 200
	maxText     = 10_000
	maxRendered = 64 << 10
)

// linkMails are the emails that are of no use without their link.
var linkMails = []accounts.Template{accounts.VerifyEmailMail, accounts.ResetPasswordMail, accounts.ChangeEmailMail}

// Layouts implements apps.Layouts: ward's emails and the rules for the
// templates that replace them.
type Layouts struct{}

// Builtins returns ward's templates by name.
func (Layouts) Builtins() []app.MailTemplate {
	all := make([]app.MailTemplate, 0, len(layouts))
	for name, l := range layouts {
		all = append(all, app.MailTemplate{Name: string(name), Subject: l.source.Subject, Text: l.source.Text})
	}
	slices.SortFunc(all, func(a, b app.MailTemplate) int { return strings.Compare(a.Name, b.Name) })
	return all
}

// Check renders t with sample values, so that a template which cannot be
// used is refused when it is set rather than when it is due.
func (Layouts) Check(t app.MailTemplate) error {
	name := accounts.Template(t.Name)
	if _, ok := layouts[name]; !ok {
		return app.ErrUnknownMailTemplate
	}
	if err := veto.All(
		veto.Field("subject", t.Subject, veto.Required, veto.MaxRunes(maxSubject)),
		veto.Field("text", t.Text, veto.Required, veto.MaxRunes(maxText)),
	); err != nil {
		return err
	}
	sample := accounts.Mail{
		Template: name, To: "user@example.com", AppName: "App", NewEmail: "new@example.com",
		Link: "https://example.com/page?token=sample", LinkLifetime: time.Hour,
	}
	l, err := compile(t)
	if err == nil {
		var rendered smtp.Mail
		if rendered, err = l.render(sample); err == nil {
			if slices.Contains(linkMails, name) && !strings.Contains(rendered.Text, sample.Link) {
				return veto.Field("text", t.Text, func(string) error {
					return veto.Fail("MISSING_LINK", "must include {{.Link}}")
				})
			}
			_, err = smtp.Message(Topic, rendered)
		}
	}
	var invalid *templateError
	field, value := "text", t.Text
	if errors.As(err, &invalid) && invalid.subject {
		field, value = "subject", t.Subject
	}
	if err != nil {
		return veto.Field(field, value, func(string) error { return veto.Fail("INVALID_TEMPLATE", err.Error()) })
	}
	return nil
}

// templateError is a failure of one of a template's two parts.
type templateError struct {
	subject bool
	err     error
}

func (e *templateError) Error() string { return e.err.Error() }
func (e *templateError) Unwrap() error { return e.err }

// compile parses an app's template. Loops and calls of other templates are
// refused: an email needs neither, and either can run all but forever
// without writing anything.
func compile(t app.MailTemplate) (layout, error) {
	subject, err := newTemplate("subject").Parse(t.Subject)
	if err != nil {
		return layout{}, &templateError{subject: true, err: err}
	}
	body, err := newTemplate("text").Parse(t.Text)
	if err != nil {
		return layout{}, &templateError{err: err}
	}
	if repeats(subject.Root) {
		return layout{}, &templateError{subject: true, err: errRepeats}
	}
	if repeats(body.Root) {
		return layout{}, &templateError{err: errRepeats}
	}
	return layout{subject: subject, body: body}, nil
}

var errRepeats = errors.New("mail: range and template actions are not allowed")

// repeats reports whether n holds a range or template action.
func repeats(n ast.Node) bool {
	switch n := n.(type) {
	case *ast.RangeNode, *ast.TemplateNode:
		return true
	case *ast.IfNode:
		return repeats(n.List) || repeats(n.ElseList)
	case *ast.WithNode:
		return repeats(n.List) || repeats(n.ElseList)
	case *ast.ListNode:
		return n != nil && slices.ContainsFunc(n.Nodes, repeats)
	}
	return false
}

// bounded is a buffer that refuses to grow past maxRendered.
type bounded struct{ bytes.Buffer }

func (b *bounded) Write(p []byte) (int, error) {
	if b.Len()+len(p) > maxRendered {
		return 0, errors.New("mail: the template produces too much")
	}
	return b.Buffer.Write(p)
}
