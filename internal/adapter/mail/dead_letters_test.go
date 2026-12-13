package mail

import (
	"bytes"
	"log/slog"
	"strings"
	"testing"

	"github.com/luminyra/dove"
)

func TestDeadLettersLogWithoutTheMail(t *testing.T) {
	var out bytes.Buffer
	pub := DeadLetters(slog.New(slog.NewTextHandler(&out, nil)))
	err := pub.Publish(t.Context(), dove.Message{
		ID: "m1", Topic: Topic + ".dlq", Payload: []byte("https://shop.example.com/reset?token=secret"),
		Headers: map[string]string{"dove-original-topic": Topic, "dove-attempt": "3", "dove-error": "550 mailbox unavailable"},
	})
	if err != nil {
		t.Fatal(err)
	}
	log := out.String()
	for _, want := range []string{"level=ERROR", "message_id=m1", "topic=" + Topic, "attempt=3", `error="550 mailbox unavailable"`} {
		if !strings.Contains(log, want) {
			t.Errorf("log %q lacks %q", log, want)
		}
	}
	if strings.Contains(log, "secret") {
		t.Errorf("log %q holds the mail", log)
	}
}
