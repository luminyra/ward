package apps_test

import (
	"context"
	"errors"
	"slices"
	"testing"
	"uuid"

	"github.com/luminyra/ward/internal/application/apps"
	"github.com/luminyra/ward/internal/domain/app"
	"github.com/luminyra/ward/pkg/clock"
)

// templates keeps apps' templates in memory.
type templates struct {
	byName map[string]app.MailTemplate
	err    error
}

func (r templates) Get(context.Context, uuid.UUID, string) (app.MailTemplate, error) {
	return app.MailTemplate{}, errors.New("not used")
}

func (r templates) List(context.Context, uuid.UUID) ([]app.MailTemplate, error) {
	var all []app.MailTemplate
	for _, t := range r.byName {
		all = append(all, t)
	}
	return all, r.err
}

func (r templates) Put(_ context.Context, _ uuid.UUID, t app.MailTemplate) error {
	if r.err == nil {
		r.byName[t.Name] = t
	}
	return r.err
}

func (r templates) Delete(_ context.Context, _ uuid.UUID, name string) error {
	if r.err == nil {
		delete(r.byName, name)
	}
	return r.err
}

// layouts has two emails and refuses an empty subject.
type layouts struct{}

var errEmpty = errors.New("empty subject")

func (layouts) Builtins() []app.MailTemplate {
	return []app.MailTemplate{{Name: "a", Subject: "A", Text: "a"}, {Name: "b", Subject: "B", Text: "b"}}
}

func (layouts) Check(t app.MailTemplate) error {
	if t.Subject == "" {
		return errEmpty
	}
	return nil
}

func TestMailTemplates(t *testing.T) {
	s := newStore()
	held := templates{byName: map[string]app.MailTemplate{}}
	manager := &apps.Manager{Apps: s, Templates: held, Layouts: layouts{}, Cache: &cache{}, Clock: clock.Fixed(now)}
	ctx := t.Context()
	a, _ := manager.Create(ctx, apps.NewApp{Name: "Shop"})
	ours := app.MailTemplate{Name: "b", Subject: "乙", Text: "b2"}

	if got, err := manager.SetMailTemplate(ctx, a.ID(), ours); err != nil || !got.Custom || got.MailTemplate != ours {
		t.Fatalf("set: %v", err)
	}
	all, err := manager.MailTemplates(ctx, a.ID())
	want := []apps.MailTemplate{{MailTemplate: layouts{}.Builtins()[0]}, {MailTemplate: ours, Custom: true}}
	if err != nil || !slices.Equal(all, want) {
		t.Fatalf("got %v, %v", all, err)
	}
	if got, err := manager.ResetMailTemplate(ctx, a.ID(), "b"); err != nil || got.Custom || got.Subject != "B" || len(held.byName) != 0 {
		t.Fatalf("reset: %v", err)
	}
	if _, err := manager.ResetMailTemplate(ctx, a.ID(), "c"); !errors.Is(err, app.ErrUnknownMailTemplate) {
		t.Fatalf("got %v", err)
	}
	if _, err := manager.SetMailTemplate(ctx, a.ID(), app.MailTemplate{Name: "a"}); !errors.Is(err, errEmpty) || len(held.byName) != 0 {
		t.Fatalf("got %v", err)
	}

	unknown := uuid.NewV7()
	for name, err := range map[string]error{
		"list":  second(manager.MailTemplates(ctx, unknown)),
		"set":   second(manager.SetMailTemplate(ctx, unknown, ours)),
		"reset": second(manager.ResetMailTemplate(ctx, unknown, "b")),
	} {
		if !errors.Is(err, app.ErrNotFound) {
			t.Errorf("%s of an unknown app: %v", name, err)
		}
	}
	broken := errors.New("database down")
	manager.Templates = templates{byName: held.byName, err: broken}
	for name, err := range map[string]error{
		"list":  second(manager.MailTemplates(ctx, a.ID())),
		"set":   second(manager.SetMailTemplate(ctx, a.ID(), ours)),
		"reset": second(manager.ResetMailTemplate(ctx, a.ID(), "b")),
	} {
		if !errors.Is(err, broken) {
			t.Errorf("%s: got %v", name, err)
		}
	}
}
