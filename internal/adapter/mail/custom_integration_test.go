//go:build integration

package mail_test

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"
	"time"
	"uuid"

	"github.com/luminyra/dove"
	"github.com/luminyra/ward/internal/adapter/mail"
	"github.com/luminyra/ward/internal/adapter/persistence"
	"github.com/luminyra/ward/internal/adapter/persistence/dbtest"
	"github.com/luminyra/ward/internal/application/accounts"
	"github.com/luminyra/ward/internal/domain/app"
)

// An app's template replaces ward's, and ward's is sent when it fails.
func TestOutboxUsesTheAppsTemplate(t *testing.T) {
	db := dbtest.DB(t)
	ctx := t.Context()
	shop, _ := app.New(uuid.NewV7(), "Shop", time.Now())
	if err := persistence.NewAppRepository(db).Add(ctx, shop); err != nil {
		t.Fatal(err)
	}
	templates := persistence.NewMailTemplateRepository(db)
	logs := &syncBuffer{}
	published := &captured{}
	mailer := mail.NewOutbox(db, published, templates, slog.New(slog.NewTextHandler(logs, nil)))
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
	put("{{.AppName}} changed", "custom text for {{.AppName}}")
	if got := send(accounts.PasswordChangedMail); !strings.Contains(got, "custom text for Shop") || !strings.Contains(got, "Shop changed") {
		t.Fatalf("the app's template: %s", got)
	}
	if got := send(accounts.AccountDeletedMail); !strings.Contains(got, "was deleted") {
		t.Fatalf("another email: %s", got)
	}
	for _, broken := range []string{"{{.Gone}}", "{{"} {
		put("subject", broken)
		if got := send(accounts.PasswordChangedMail); !strings.Contains(got, "was just changed") {
			t.Fatalf("a broken template: %s", got)
		}
	}
	if !strings.Contains(logs.String(), "mail template failed") {
		t.Fatalf("log: %s", logs.String())
	}

	all, err := templates.List(ctx, shop.ID())
	if err != nil || len(all) != 1 || all[0].Text != "{{" {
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
