//go:build integration

package mail_test

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/luminyra/cask/casktest"
	"github.com/luminyra/dove/outbox"
	"github.com/luminyra/dove/smtp"
	"github.com/luminyra/dove/smtp/smtptest"
	"github.com/luminyra/ward/internal/adapter/mail"
	"github.com/luminyra/ward/internal/adapter/persistence"
	"github.com/luminyra/ward/internal/adapter/persistence/migrations"
	"github.com/luminyra/ward/internal/application/accounts"
	"github.com/luminyra/ward/pkg/clock"
)

// Mail staged in a transaction leaves only if it commits, and the relay
// delivers it over SMTP.
func TestOutboxDeliversCommittedMail(t *testing.T) {
	db := casktest.Open(t, "WARD_TEST_DATABASE_URL", migrations.FS)
	box, err := outbox.New(db.Pool(), outbox.Config{Dialect: outbox.Postgres})
	if err != nil {
		t.Fatal(err)
	}
	mailer := mail.NewOutbox(db, box.TxPublisher(db.TxOf), persistence.NewMailTemplateRepository(db), clock.System{})
	ctx := t.Context()
	welcome := accounts.Mail{Template: accounts.VerifyEmailMail, To: "ada@example.test", AppName: "Shop", Link: "https://shop.example.test/v?token=t"}

	rolledBack := errors.New("roll back")
	if err := db.Tx(ctx, func(ctx context.Context) error {
		if err := mailer.Send(ctx, accounts.Mail{Template: accounts.VerifyEmailMail, To: "lost@example.test", AppName: "Shop"}); err != nil {
			return err
		}
		return rolledBack
	}); !errors.Is(err, rolledBack) {
		t.Fatal(err)
	}
	if err := mailer.Send(ctx, welcome); err != nil {
		t.Fatal(err)
	}
	if err := mailer.Send(ctx, accounts.Mail{Template: "nope"}); err == nil {
		t.Fatal("an unknown template was staged")
	}

	server := smtptest.Start(t)
	logs := &syncBuffer{}
	sender, err := smtp.New(smtp.Config{Addr: server.Addr, From: "no-reply@example.test", Security: smtp.Plaintext}, slog.New(slog.NewTextHandler(logs, nil)))
	if err != nil {
		t.Fatal(err)
	}
	relay := box.Relay(sender, outbox.RelayConfig{Interval: 50 * time.Millisecond})
	if err := relay.Start(ctx); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := relay.Shutdown(context.WithoutCancel(ctx)); err != nil {
			t.Error(err)
		}
	}()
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
	// The delivery is logged, without the recipient's address.
	if out := logs.String(); !strings.Contains(out, `msg="mail sent"`) || strings.Contains(out, "ada@") {
		t.Fatalf("log: %s", out)
	}
}

// syncBuffer is a bytes.Buffer that the relay may write while the test reads.
type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}
