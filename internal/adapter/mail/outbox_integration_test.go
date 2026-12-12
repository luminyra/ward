//go:build integration

package mail_test

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/luminyra/dove/outbox"
	"github.com/luminyra/ward/internal/adapter/mail"
	"github.com/luminyra/ward/internal/adapter/mail/mailtest"
	"github.com/luminyra/ward/internal/application/user/port"
	"github.com/luminyra/ward/internal/infrastructure/database/dbtest"
)

// Mail staged in a transaction leaves only if it commits, and the relay
// delivers it over SMTP.
func TestOutboxDeliversCommittedMail(t *testing.T) {
	db := dbtest.DB(t)
	box, err := outbox.New(db.Pool(), outbox.Config{Dialect: outbox.Postgres})
	if err != nil {
		t.Fatal(err)
	}
	mailer := mail.NewOutbox(db, box)
	ctx := t.Context()
	welcome := port.Mail{Template: port.VerifyEmailMail, To: "ada@example.test", AppName: "Shop", Link: "https://shop.example.test/v?token=t"}

	rolledBack := errors.New("roll back")
	if err := db.Tx(ctx, func(ctx context.Context) error {
		if err := mailer.Send(ctx, port.Mail{Template: port.VerifyEmailMail, To: "lost@example.test", AppName: "Shop"}); err != nil {
			return err
		}
		return rolledBack
	}); !errors.Is(err, rolledBack) {
		t.Fatal(err)
	}
	if err := mailer.Send(ctx, welcome); err != nil {
		t.Fatal(err)
	}
	if err := mailer.Send(ctx, port.Mail{Template: "nope"}); err == nil {
		t.Fatal("an unknown template was staged")
	}

	server := mailtest.Start(t)
	smtp, err := mail.NewSMTP(mail.SMTPConfig{Addr: server.Addr, From: "no-reply@example.test", Security: mail.Plaintext}, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	relay := box.Relay(smtp, outbox.RelayConfig{Interval: 50 * time.Millisecond})
	if err := relay.Start(ctx); err != nil {
		t.Fatal(err)
	}
	defer relay.Shutdown(context.Background())
	select {
	case <-server.Arrived():
	case <-time.After(10 * time.Second):
		t.Fatal("the committed mail did not arrive")
	}
	time.Sleep(200 * time.Millisecond) // Room for a wrongly sent second mail.
	got := server.Messages()
	if len(got) != 1 || got[0].To[0] != "ada@example.test" || !strings.Contains(got[0].Text, welcome.Link) {
		t.Fatalf("got %+v", got)
	}
}
