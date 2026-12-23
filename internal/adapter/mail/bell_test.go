package mail

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
	"uuid"

	"github.com/luminyra/dove"
	"github.com/luminyra/dove/smtp"
	"github.com/luminyra/hail"
	"github.com/luminyra/resil"
	"github.com/luminyra/ward/internal/application/accounts"
)

type fixed time.Time

func (f fixed) Now() time.Time { return time.Time(f) }

var staged = time.Date(2026, 12, 23, 8, 0, 0, 0, time.UTC)

// stagedMail is m as the outbox stages it.
func stagedMail(t *testing.T, id string, m accounts.Mail) dove.Message {
	t.Helper()
	msg, err := smtp.Message(Topic, smtp.Mail{To: m.To, Subject: "Subject", Text: "Text " + m.Link + m.Code})
	if err != nil {
		t.Fatal(err)
	}
	msg.ID, msg.Time, msg.Headers = id, staged, headers(m, staged)
	return msg
}

// bell answers with status and keeps the requests it could verify.
type fakeBell struct {
	status int
	ids    []string
	bodies []map[string]any
}

func startBell(t *testing.T, secret hail.Secret) (*fakeBell, hail.Endpoint) {
	b := &fakeBell{status: http.StatusNoContent}
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		payload, err := hail.Verifier{Secrets: []hail.Secret{secret}}.VerifyRequest(r)
		if err != nil {
			t.Error(err)
		}
		var body map[string]any
		if err := json.Unmarshal(payload, &body); err != nil {
			t.Error(err)
		}
		b.ids, b.bodies = append(b.ids, r.Header.Get(hail.HeaderID)), append(b.bodies, body)
		w.WriteHeader(b.status)
		_, _ = io.WriteString(w, "about ada@example.test")
	}))
	t.Cleanup(s.Close)
	return b, hail.Endpoint{URL: s.URL + "/hooks/ward/mail", Secrets: []hail.Secret{secret}}
}

func TestBellGetsEachKindOfMail(t *testing.T) {
	bell, endpoint := startBell(t, hail.NewSecret())
	b := NewBell(endpoint, fixed(staged), slog.New(slog.DiscardHandler))
	id := uuid.NewV7()
	unmarked := stagedMail(t, "4", accounts.Mail{To: "ada@example.test"})
	unmarked.Headers = nil
	for i, c := range []struct {
		msg                    dove.Message
		kind, template, expire string
	}{
		{stagedMail(t, "1", accounts.Mail{AppID: id, Template: accounts.ResetPasswordMail, To: "ada@example.test", Link: "https://x/?t=1", LinkLifetime: time.Hour}), "mail.link", "reset_password", "2026-12-23T09:00:00Z"},
		{stagedMail(t, "2", accounts.Mail{AppID: id, Template: accounts.VerificationCodeMail, To: "ada@example.test", Code: "123456", CodeLifetime: 10 * time.Minute}), "mail.code", "verification_code", "2026-12-23T08:10:00Z"},
		{stagedMail(t, "3", accounts.Mail{AppID: id, Template: accounts.PasswordChangedMail, To: "ada@example.test"}), "mail.notice", "password_changed", ""},
		// Staged by a ward from before the headers: taken for a link.
		{unmarked, "mail.link", "", "2026-12-23T09:00:00Z"},
	} {
		if err := b.Publish(t.Context(), c.msg); err != nil {
			t.Fatal(err)
		}
		data, _ := bell.bodies[i]["data"].(map[string]any)
		expire, _ := data["expireTime"].(string)
		if bell.ids[i] != c.msg.ID || bell.bodies[i]["type"] != c.kind || data["template"] != c.template || expire != c.expire ||
			data["to"] != "ada@example.test" || data["subject"] != "Subject" || !strings.HasPrefix(data["text"].(string), "Text ") {
			t.Errorf("%s: %v", c.kind, bell.bodies[i])
		}
		if c.template != "" && data["appId"] != id.String() {
			t.Errorf("%s: app %v", c.kind, data["appId"])
		}
	}
}

// Only bell's word that a mail can never be sent ends it; nothing of the mail
// or of bell's answer is in the error or the log.
func TestBellAnswers(t *testing.T) {
	bell, endpoint := startBell(t, hail.NewSecret())
	var logs bytes.Buffer
	b := NewBell(endpoint, fixed(staged), slog.New(slog.NewTextHandler(&logs, nil)))
	msg := stagedMail(t, "1", accounts.Mail{To: "ada@example.test", Link: "https://x/?t=topsecret", LinkLifetime: time.Hour})
	for status, permanent := range map[int]bool{401: false, 404: false, 429: false, 500: false, 503: false, 301: false, 413: true, 422: true} {
		bell.status = status
		err := b.Publish(t.Context(), msg)
		if err == nil || resil.IsStop(err) != permanent || strings.Contains(err.Error(), "ada@") {
			t.Errorf("%d: %v, permanent %v", status, err, resil.IsStop(err))
		}
	}
	down := NewBell(hail.Endpoint{URL: "http://127.0.0.1:1/", Secrets: endpoint.Secrets}, fixed(staged), slog.New(slog.NewTextHandler(&logs, nil)))
	if err := down.Publish(t.Context(), msg); err == nil || resil.IsStop(err) {
		t.Errorf("bell down: %v", err)
	}
	if err := b.Publish(t.Context(), dove.Message{ID: "2", Payload: []byte(`"topsecret`)}); !resil.IsStop(err) || strings.Contains(err.Error(), "topsecret") {
		t.Errorf("unreadable: %v", err)
	}
	bell.status = http.StatusNoContent
	if err := b.Publish(t.Context(), msg); err != nil {
		t.Error(err)
	}
	if out := logs.String(); !strings.Contains(out, "mail handed to bell") || strings.Contains(out, "topsecret") || strings.Contains(out, "ada@") {
		t.Errorf("log:\n%s", out)
	}
}

func TestExpiredMailIsDropped(t *testing.T) {
	link := accounts.Mail{To: "ada@example.test", Template: accounts.ResetPasswordMail, Link: "https://x/?t=topsecret", LinkLifetime: time.Hour}
	msgs := []dove.Message{
		stagedMail(t, "link", link),
		stagedMail(t, "code", accounts.Mail{To: "ada@example.test", Code: "123456", CodeLifetime: 10 * time.Minute}),
		stagedMail(t, "notice", accounts.Mail{To: "ada@example.test"}),
	}
	for after, want := range map[time.Duration]string{
		9 * time.Minute:  "link code notice",
		10 * time.Minute: "link notice",
		time.Hour:        "notice",
	} {
		var logs bytes.Buffer
		got := &sent{}
		if err := Unexpired(got, fixed(staged.Add(after)), slog.New(slog.NewTextHandler(&logs, nil))).Publish(t.Context(), msgs...); err != nil {
			t.Fatal(err)
		}
		if ids := strings.Join(got.ids, " "); ids != want {
			t.Errorf("after %s: %s, want %s", after, ids, want)
		}
		if out := logs.String(); strings.Count(out, "expired") < 3-len(got.ids) || strings.Contains(out, "topsecret") || strings.Contains(out, "ada@") {
			t.Errorf("log:\n%s", out)
		}
	}
	if err := Unexpired(&sent{err: io.EOF}, fixed(staged), slog.New(slog.DiscardHandler)).Publish(t.Context(), msgs...); err != io.EOF { //nolint:errorlint // It is returned as it is.
		t.Errorf("a failure: %v", err)
	}
}

// sent keeps the IDs of what is published, or fails with err.
type sent struct {
	ids []string
	err error
}

func (s *sent) Publish(_ context.Context, msgs ...dove.Message) error {
	for _, m := range msgs {
		if s.err == nil {
			s.ids = append(s.ids, m.ID)
		}
	}
	return s.err
}
