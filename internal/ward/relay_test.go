package ward

import (
	"bytes"
	"log/slog"
	"strconv"
	"strings"
	"testing"

	"github.com/luminyra/dove/smtp"
	"github.com/luminyra/dove/smtp/smtptest"
	"github.com/luminyra/resil"
	"github.com/luminyra/ward/internal/adapter/mail"
)

// A bounced mail fails for good, which the relay hands to the dead-letter
// publisher: that logs one error that names neither the recipient nor the
// link, and as it succeeds the relay deletes the row (Retention < 0).
// TestRelayKeepsNoMailInTheTable in relay_integration_test.go runs the relay.
func TestBouncedMailIsLoggedWithoutItsContent(t *testing.T) {
	server := smtptest.Start(t)
	server.Reject["ada@example.test"] = true
	var logs bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&logs, nil))
	sender, err := smtp.New(smtp.Config{Addr: server.Addr, From: "no-reply@example.test", Security: smtp.Plaintext}, logger)
	if err != nil {
		t.Fatal(err)
	}
	msg, err := smtp.Message(mail.Topic, smtp.Mail{To: "ada@example.test", Subject: "Reset", Text: "https://shop.example.test/r?token=secret-token"})
	if err != nil {
		t.Fatal(err)
	}
	msg.ID = "m1"
	err = sender.Publish(t.Context(), msg)
	if !resil.IsStop(err) {
		t.Fatalf("got %v, want a permanent failure", err)
	}

	// The headers the relay adds to a dead letter.
	msg.Headers = map[string]string{"dove-error": err.Error(), "dove-original-topic": mail.Topic, "dove-attempt": strconv.Itoa(1)}
	msg.Topic = mail.Topic + ".dlq"
	if err := relayConfig(smtpTransport, logger).DeadLetter.Publish(t.Context(), msg); err != nil {
		t.Fatal(err)
	}
	out := logs.String()
	if strings.Count(out, "level=ERROR") != 1 || !strings.Contains(out, "message_id=m1") || !strings.Contains(out, "RCPT TO") {
		t.Errorf("want one error naming the message and the refused stage, got:\n%s", out)
	}
	for _, secret := range []string{"ada@", "secret-token"} {
		if strings.Contains(out, secret) {
			t.Errorf("the log holds %q:\n%s", secret, out)
		}
	}
}
