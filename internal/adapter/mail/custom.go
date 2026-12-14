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

// compile parses an app's template and refuses what an email has no use for.
func compile(t app.MailTemplate) (layout, error) {
	subject, err := newTemplate("subject").Parse(t.Subject)
	if err == nil {
		err = restrict(subject.Root)
	}
	if err != nil {
		return layout{}, &templateError{subject: true, err: err}
	}
	body, err := newTemplate("text").Parse(t.Text)
	if err == nil {
		err = restrict(body.Root)
	}
	if err != nil {
		return layout{}, &templateError{err: err}
	}
	return layout{subject: subject, body: body}, nil
}

// functions are those a template may call: none of them makes a value
// longer than it was given.
var functions = []string{"and", "eq", "ge", "gt", "le", "len", "lifetime", "lt", "ne", "not", "or"}

var errNotAllowed = errors.New("mail: a template may only use the values, if, with, comparisons and lifetime")

// restrict fails unless n only places values and chooses between texts.
// Loops and calls of other templates can run all but forever, and
// variables and functions such as print can double a string until memory
// runs out, all without writing anything for the output's bound to stop.
func restrict(n ast.Node) error {
	var parts []ast.Node
	switch n := n.(type) {
	case *ast.TextNode, *ast.CommentNode, *ast.FieldNode, *ast.DotNode,
		*ast.StringNode, *ast.NumberNode, *ast.BoolNode, *ast.NilNode:
	case *ast.VariableNode:
		if n.Ident[0] != "$" {
			return errNotAllowed
		}
	case *ast.IdentifierNode:
		if !slices.Contains(functions, n.Ident) {
			return errNotAllowed
		}
	case *ast.ChainNode:
		parts = []ast.Node{n.Node}
	case *ast.ActionNode:
		parts = []ast.Node{n.Pipe}
	case *ast.IfNode:
		parts = branch(&n.BranchNode)
	case *ast.WithNode:
		parts = branch(&n.BranchNode)
	case *ast.ListNode:
		parts = n.Nodes
	case *ast.CommandNode:
		parts = n.Args
	case *ast.PipeNode:
		if len(n.Decl) > 0 {
			return errNotAllowed
		}
		for _, c := range n.Cmds {
			parts = append(parts, c)
		}
	default:
		return errNotAllowed
	}
	for _, part := range parts {
		if err := restrict(part); err != nil {
			return err
		}
	}
	return nil
}

// branch returns what an if or with holds.
func branch(n *ast.BranchNode) []ast.Node {
	parts := []ast.Node{n.Pipe, n.List}
	if n.ElseList != nil {
		parts = append(parts, n.ElseList)
	}
	return parts
}

// bounded is a buffer that refuses to grow past maxRendered.
type bounded struct{ bytes.Buffer }

func (b *bounded) Write(p []byte) (int, error) {
	if b.Len()+len(p) > maxRendered {
		return 0, errors.New("mail: the template produces too much")
	}
	return b.Buffer.Write(p)
}
