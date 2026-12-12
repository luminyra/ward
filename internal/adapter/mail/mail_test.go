package mail

import (
	"encoding/json"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/luminyra/dove"
	"github.com/luminyra/ward/internal/adapter/mail/mailtest"
	"github.com/luminyra/ward/internal/application/user/port"
)

func TestRender(t *testing.T) {
	for template := range layouts {
		m, err := render(port.Mail{Template: template, To: "ada@example.test", AppName: "Shop\r\nBcc: evil@example.test", Link: "https://shop.example.com/x?token=abc"})
		if err != nil {
			t.Fatal(err)
		}
		if strings.ContainsAny(m.Subject, "\r\n") || !strings.Contains(m.Subject, "Shop Bcc") {
			t.Errorf("%s: subject %q kept a line break", template, m.Subject)
		}
		wantsLink := template == port.VerifyEmailMail || template == port.ResetPasswordMail
		if strings.Contains(m.Text, "https://shop.example.com/x?token=abc") != wantsLink {
			t.Errorf("%s: the link is wrongly present or missing", template)
		}
	}
	if _, err := render(port.Mail{Template: "nope"}); err == nil {
		t.Fatal("an unknown template rendered")
	}
}

func payload(t *testing.T, m message) dove.Message {
	data, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	return dove.Message{ID: "1", Payload: data}
}

func TestSMTP(t *testing.T) {
	server := mailtest.Start(t)
	server.Reject["gone@example.test"] = true
	s, err := NewSMTP(SMTPConfig{Addr: server.Addr, From: "Ward <no-reply@example.test>", Security: Plaintext}, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	err = s.Publish(t.Context(),
		payload(t, message{To: "ada@example.test", Subject: "Grüße", Text: "line one\nline two with a very long tail " + strings.Repeat("x", 100) + "\n"}),
		dove.Message{ID: "2", Payload: []byte("not json")},
		payload(t, message{To: "gone@example.test", Subject: "x", Text: "x"}),
		payload(t, message{To: "not an address", Subject: "x", Text: "x"}),
	)
	if err != nil {
		t.Fatal(err)
	}
	got := server.Messages()
	if len(got) != 1 {
		t.Fatalf("got %d messages, want only the deliverable one", len(got))
	}
	m := got[0]
	if m.From != "no-reply@example.test" || len(m.To) != 1 || m.To[0] != "ada@example.test" || m.Subject != "Grüße" ||
		!strings.HasPrefix(m.Text, "line one\nline two") || !strings.Contains(m.Text, strings.Repeat("x", 100)) {
		t.Fatalf("got %+v", m)
	}
}

func TestSMTPFailuresAreRetried(t *testing.T) {
	logger := slog.New(slog.DiscardHandler)
	server := mailtest.Start(t)
	for name, cfg := range map[string]SMTPConfig{
		"no listener":      {Addr: "127.0.0.1:1", Security: Plaintext, Timeout: time.Second},
		"STARTTLS missing": {Addr: server.Addr, Security: StartTLS},
		"TLS not spoken":   {Addr: server.Addr, Security: ImplicitTLS, Timeout: time.Second},
		"auth without TLS": {Addr: server.Addr, Security: Plaintext, Username: "u", Password: "p"},
	} {
		cfg.From = "no-reply@example.test"
		s, err := NewSMTP(cfg, logger)
		if err != nil {
			t.Fatal(err)
		}
		if err := s.Publish(t.Context(), payload(t, message{To: "ada@example.test", Subject: "x", Text: "x"})); err == nil {
			t.Errorf("%s: the delivery did not fail", name)
		}
	}
	if len(server.Messages()) != 0 {
		t.Fatal("a failed delivery arrived")
	}
}

func TestNewSMTP(t *testing.T) {
	logger := slog.New(slog.DiscardHandler)
	for name, cfg := range map[string]SMTPConfig{
		"no port":      {Addr: "mail.example.test", From: "a@example.test", Security: StartTLS},
		"bad sender":   {Addr: "mail.example.test:587", From: "nope", Security: StartTLS},
		"bad security": {Addr: "mail.example.test:587", From: "a@example.test", Security: "ssl"},
	} {
		if _, err := NewSMTP(cfg, logger); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	s, err := NewSMTP(SMTPConfig{Addr: "mail.example.test:465", From: "a@example.test", Security: ImplicitTLS}, logger)
	if err != nil || s.tlsConfig().ServerName != "mail.example.test" || s.cfg.Timeout != 30*time.Second {
		t.Fatalf("defaults: %v", err)
	}
}
