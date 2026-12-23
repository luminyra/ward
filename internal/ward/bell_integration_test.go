//go:build integration

package ward

import (
	"context"
	"encoding/json"
	"log/slog"
	"net"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/luminyra/cask/casktest"
	"github.com/luminyra/dove/outbox"
	"github.com/luminyra/hail"
	"github.com/luminyra/ward/internal/adapter/mail"
	"github.com/luminyra/ward/internal/adapter/persistence"
	"github.com/luminyra/ward/internal/adapter/persistence/migrations"
	"github.com/luminyra/ward/internal/application/accounts"
	"github.com/luminyra/ward/pkg/clock"
)

// While bell is down, mail waits in the outbox. Once bell is back it gets
// each mail that still works, and one whose link expired meanwhile is
// dropped. Nothing stays in the table.
func TestMailWaitsForBell(t *testing.T) {
	db := casktest.Open(t, "WARD_TEST_DATABASE_URL", migrations.FS)
	box, err := outbox.New(db.Pool(), outbox.Config{Dialect: outbox.Postgres})
	if err != nil {
		t.Fatal(err)
	}
	// An address where nothing listens yet.
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := l.Addr().String()
	_ = l.Close()

	secret, logs := hail.NewSecret(), &syncBuffer{}
	logger := slog.New(slog.NewTextHandler(logs, nil))
	cfg := Config{Mail: MailConfig{Transport: bellTransport, Bell: BellConfig{URL: "http://" + addr + "/hooks/ward/mail", Secret: secret.Encode()}}}
	sender, err := newMailer(cfg, clock.System{}, logger)
	if err != nil {
		t.Fatal(err)
	}
	relayCfg := relayConfig(bellTransport, logger)
	if relayCfg.Retry.MaxDelay != time.Minute {
		t.Errorf("retry: %+v", relayCfg.Retry)
	}
	relayCfg.Interval, relayCfg.Retry.Delay, relayCfg.Retry.MaxDelay = 50*time.Millisecond, 50*time.Millisecond, 100*time.Millisecond
	relay := box.Relay(sender, relayCfg)
	ctx := t.Context()
	if err := relay.Start(ctx); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := relay.Shutdown(context.WithoutCancel(ctx)); err != nil {
			t.Error(err)
		}
	}()

	mailer := mail.NewOutbox(db, box.TxPublisher(db.TxOf), persistence.NewMailTemplateRepository(db), clock.System{})
	for to, lifetime := range map[string]time.Duration{"ada@example.test": time.Hour, "late@example.test": 300 * time.Millisecond} {
		if err := mailer.Send(ctx, accounts.Mail{Template: accounts.ResetPasswordMail, To: to, AppName: "Shop",
			Link: "https://shop.example.test/r?token=secret-token", LinkLifetime: lifetime}); err != nil {
			t.Fatal(err)
		}
	}
	rows := func() (n int) {
		if err := db.Pool().QueryRowContext(ctx, "SELECT count(*) FROM dove_outbox").Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	time.Sleep(500 * time.Millisecond)
	if n := rows(); n == 0 {
		t.Fatal("nothing waits for bell")
	}

	var mu sync.Mutex
	var got, ids []string
	if l, err = net.Listen("tcp", addr); err != nil {
		t.Skipf("the address was taken meanwhile: %v", err)
	}
	server := &http.Server{ReadHeaderTimeout: time.Second, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := hail.Verifier{Secrets: []hail.Secret{secret}}.VerifyRequest(r)
		if err != nil {
			t.Error(err)
		}
		var b struct{ Data struct{ To string } }
		if err := json.Unmarshal(body, &b); err != nil {
			t.Error(err)
		}
		mu.Lock()
		defer mu.Unlock()
		got, ids = append(got, b.Data.To), append(ids, r.Header.Get(hail.HeaderID))
		if len(got) == 1 {
			// bell has it, but ward does not hear so: it asks again.
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})}
	go func() { _ = server.Serve(l) }()
	defer func() { _ = server.Close() }()

	deadline := time.Now().Add(10 * time.Second)
	for rows() > 0 {
		if time.Now().After(deadline) {
			t.Fatalf("%d mail rows are still in the table", rows())
		}
		time.Sleep(20 * time.Millisecond)
	}
	time.Sleep(200 * time.Millisecond)
	mu.Lock()
	defer mu.Unlock()
	if !slices.Equal(got, []string{"ada@example.test", "ada@example.test"}) || ids[0] == "" || ids[0] != ids[1] {
		t.Errorf("bell got %v as %v, want one mail twice under one ID", got, ids)
	}
	if out := logs.String(); strings.Count(out, "expired before it could be sent") != 1 || strings.Contains(out, "secret-token") || strings.Contains(out, "@example") {
		t.Errorf("log:\n%s", out)
	}
}
