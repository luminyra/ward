//go:build integration

package ward

import (
	"bytes"
	"context"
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

// The relay as ward configures it keeps no mail: a delivered mail's row and
// a bounced one's both leave the table, and the bounce is logged once at
// error without the recipient or the link.
func TestRelayKeepsNoMailInTheTable(t *testing.T) {
	db := casktest.Open(t, "WARD_TEST_DATABASE_URL", migrations.FS)
	box, err := outbox.New(db.Pool(), outbox.Config{Dialect: outbox.Postgres})
	if err != nil {
		t.Fatal(err)
	}
	mailer := mail.NewOutbox(db, box.TxPublisher(db.TxOf), persistence.NewMailTemplateRepository(db), clock.System{})
	ctx := t.Context()
	for _, to := range []string{"ada@example.test", "bounce@example.test"} {
		if err := mailer.Send(ctx, accounts.Mail{Template: accounts.ResetPasswordMail, To: to, AppName: "Shop",
			Link: "https://shop.example.test/r?token=secret-token", LinkLifetime: time.Hour}); err != nil {
			t.Fatal(err)
		}
	}

	server := smtptest.Start(t)
	server.Reject["bounce@example.test"] = true
	logs := &syncBuffer{}
	logger := slog.New(slog.NewTextHandler(logs, nil))
	sender, err := smtp.New(smtp.Config{Addr: server.Addr, From: "no-reply@example.test", Security: smtp.Plaintext}, logger)
	if err != nil {
		t.Fatal(err)
	}
	cfg := relayConfig(smtpTransport, logger)
	cfg.Interval = 50 * time.Millisecond
	relay := box.Relay(sender, cfg)
	if err := relay.Start(ctx); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := relay.Shutdown(context.WithoutCancel(ctx)); err != nil {
			t.Error(err)
		}
	}()
	deadline := time.Now().Add(10 * time.Second)
	for {
		var rows int
		if err := db.Pool().QueryRowContext(ctx, "SELECT count(*) FROM dove_outbox").Scan(&rows); err != nil {
			t.Fatal(err)
		}
		if rows == 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("%d mail rows are still in the table", rows)
		}
		time.Sleep(50 * time.Millisecond)
	}
	if got := server.Messages(); len(got) != 1 || got[0].To[0] != "ada@example.test" {
		t.Fatalf("got %+v", got)
	}
	out := logs.String()
	if strings.Count(out, `msg="mail not delivered and dropped"`) != 1 {
		t.Errorf("want one dead-letter error, got:\n%s", out)
	}
	for _, secret := range []string{"bounce@", "ada@", "secret-token"} {
		if strings.Contains(out, secret) {
			t.Errorf("the log holds %q:\n%s", secret, out)
		}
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
