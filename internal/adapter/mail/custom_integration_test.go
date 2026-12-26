//go:build integration

package mail_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
	"uuid"

	"github.com/luminyra/cask/casktest"
	"github.com/luminyra/dove"
	"github.com/luminyra/ward/internal/adapter/mail"
	"github.com/luminyra/ward/internal/adapter/persistence"
	"github.com/luminyra/ward/internal/adapter/persistence/migrations"
	"github.com/luminyra/ward/internal/application/accounts"
	"github.com/luminyra/ward/internal/domain/app"
	"github.com/luminyra/ward/pkg/clock"
)

// An app's template replaces ward's for that email alone.
func TestOutboxUsesTheAppsTemplate(t *testing.T) {
	db := casktest.Open(t, "WARD_TEST_DATABASE_URL", migrations.FS)
	ctx := t.Context()
	shop, _ := app.New(uuid.NewV7(), "Shop", time.Now())
	if err := persistence.NewAppRepository(db).Add(ctx, shop); err != nil {
		t.Fatal(err)
	}
	templates := persistence.NewMailTemplateRepository(db)
	published := &captured{}
	mailer := mail.NewOutbox(db, published, templates, clock.System{})
	send := func(template accounts.Template) string {
		t.Helper()
		err := mailer.Send(ctx, accounts.Mail{AppID: shop.ID(), Template: template, To: "ada@example.test", AppName: "Shop"})
		if err != nil {
			t.Fatal(err)
		}
		return string(published.last.Payload)
	}

	if got := send(accounts.PasswordChangedMail); !strings.Contains(got, "was just changed") {
		t.Fatalf("ward's template: %s", got)
	}
	put := func(subject, text string) {
		t.Helper()
		err := templates.Put(ctx, shop.ID(), app.MailTemplate{Name: "password_changed", Subject: subject, Text: text})
		if err != nil {
			t.Fatal(err)
		}
	}
	put("old", "old text")
	put("{{.AppName}} changed", "custom text for {{.AppName}}, {{.To}}")
	if got := send(accounts.PasswordChangedMail); !strings.Contains(got, "custom text for Shop, ada@example.test") || !strings.Contains(got, "Shop changed") {
		t.Fatalf("the app's template: %s", got)
	}
	if got := send(accounts.AccountDeletedMail); !strings.Contains(got, "was deleted") {
		t.Fatalf("another email: %s", got)
	}
	all, err := templates.List(ctx, shop.ID())
	if err != nil || len(all) != 1 || all[0].Text != "custom text for {{.AppName}}, {{.To}}" {
		t.Fatalf("got %v, %v", all, err)
	}
	if err := templates.Delete(ctx, shop.ID(), "password_changed"); err != nil {
		t.Fatal(err)
	}
	if _, err := templates.Get(ctx, shop.ID(), "password_changed"); !errors.Is(err, app.ErrNoMailTemplate) {
		t.Fatalf("got %v", err)
	}
	gone, cancel := context.WithCancel(ctx)
	cancel()
	for name, err := range map[string]error{
		"get":    second(templates.Get(gone, shop.ID(), "x")),
		"list":   second(templates.List(gone, shop.ID())),
		"put":    templates.Put(gone, shop.ID(), app.MailTemplate{Name: "x"}),
		"delete": templates.Delete(gone, shop.ID(), "x"),
	} {
		if err == nil || errors.Is(err, app.ErrNoMailTemplate) {
			t.Errorf("%s: a database failure was hidden: %v", name, err)
		}
	}
}

// captured keeps the last message published.
type captured struct{ last dove.Message }

func (c *captured) Publish(_ context.Context, msgs ...dove.Message) error {
	c.last = msgs[len(msgs)-1]
	return nil
}

func second[T any](_ T, err error) error { return err }
