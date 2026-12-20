package apps

import (
	"context"
	"slices"
	"uuid"

	"github.com/luminyra/ward/internal/domain/app"
)

// Layouts knows ward's own emails and what a template for one must hold.
type Layouts interface {
	// Builtins returns ward's templates, in a fixed order.
	Builtins() []app.MailTemplate
	// Check fails with app.ErrUnknownMailTemplate for a name ward has no
	// email by, and reports a template that cannot be used as a validation
	// error.
	Check(t app.MailTemplate) error
}

// MailTemplate is what an app sends by one name: ward's own template, or the
// app's replacement.
type MailTemplate struct {
	app.MailTemplate
	Custom bool
}

// MailTemplates returns what the app sends, by every name. It fails with
// app.ErrNotFound for an unknown app.
func (m *Manager) MailTemplates(ctx context.Context, appID uuid.UUID) ([]MailTemplate, error) {
	if _, err := m.Apps.Get(ctx, appID); err != nil {
		return nil, err
	}
	replaced, err := m.Templates.List(ctx, appID)
	if err != nil {
		return nil, err
	}
	var all []MailTemplate
	for _, t := range m.Layouts.Builtins() {
		sent := MailTemplate{MailTemplate: t}
		if i := slices.IndexFunc(replaced, func(r app.MailTemplate) bool { return r.Name == t.Name }); i >= 0 {
			sent = MailTemplate{MailTemplate: replaced[i], Custom: true}
		}
		all = append(all, sent)
	}
	return all, nil
}

// SetMailTemplate replaces one of the app's emails. See Layouts.Check for
// what it refuses.
func (m *Manager) SetMailTemplate(ctx context.Context, appID uuid.UUID, t app.MailTemplate) (MailTemplate, error) {
	return m.commands().setMailTemplate.Handle(ctx, SetMailTemplate{AppID: appID, Template: t})
}

// SetMailTemplate replaces the template of Template's name of the app
// AppID with Template.
type SetMailTemplate struct {
	AppID    uuid.UUID
	Template app.MailTemplate
}

type setMailTemplate struct{ m *Manager }

func (h setMailTemplate) Handle(ctx context.Context, c SetMailTemplate) (MailTemplate, error) {
	m := h.m
	if _, err := m.Apps.Get(ctx, c.AppID); err != nil {
		return MailTemplate{}, err
	}
	if err := m.Layouts.Check(c.Template); err != nil {
		return MailTemplate{}, err
	}
	if err := m.Templates.Put(ctx, c.AppID, c.Template); err != nil {
		return MailTemplate{}, err
	}
	return MailTemplate{MailTemplate: c.Template, Custom: true}, nil
}

// ResetMailTemplate returns the app to ward's own template of the name.
func (m *Manager) ResetMailTemplate(ctx context.Context, appID uuid.UUID, name string) (MailTemplate, error) {
	return m.commands().resetMailTemplate.Handle(ctx, ResetMailTemplate{AppID: appID, Name: name})
}

// ResetMailTemplate returns the app AppID to ward's own template named
// Name.
type ResetMailTemplate struct {
	AppID uuid.UUID
	Name  string
}

type resetMailTemplate struct{ m *Manager }

func (h resetMailTemplate) Handle(ctx context.Context, c ResetMailTemplate) (MailTemplate, error) {
	m := h.m
	if _, err := m.Apps.Get(ctx, c.AppID); err != nil {
		return MailTemplate{}, err
	}
	builtins := m.Layouts.Builtins()
	i := slices.IndexFunc(builtins, func(t app.MailTemplate) bool { return t.Name == c.Name })
	if i < 0 {
		return MailTemplate{}, app.ErrUnknownMailTemplate
	}
	if err := m.Templates.Delete(ctx, c.AppID, c.Name); err != nil {
		return MailTemplate{}, err
	}
	return MailTemplate{MailTemplate: builtins[i]}, nil
}
