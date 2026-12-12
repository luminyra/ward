package command_test

import (
	"errors"
	"testing"
	"time"
	"uuid"

	"github.com/luminyra/ward/internal/application/user/command"
	"github.com/luminyra/ward/internal/application/user/port"
	"github.com/luminyra/ward/internal/domain/user"
	"github.com/luminyra/ward/internal/pkg/clock"
)

func TestVerifyEmail(t *testing.T) {
	w := newWorld(t)
	u := w.register("ada@example.test", user.Active, false)
	resend := command.NewResendVerificationEmailHandler(users{w}, w.mailing())
	if _, err := resend.Handle(t.Context(), command.ResendVerificationEmailCommand{AppID: w.app.ID(), Email: "Ada@Example.test"}); err != nil {
		t.Fatal(err)
	}
	stale := w.lastLinkToken("ada@example.test", port.VerifyEmailMail)
	if _, err := resend.Handle(t.Context(), command.ResendVerificationEmailCommand{AppID: w.app.ID(), Email: "ada@example.test"}); err != nil {
		t.Fatal(err)
	}
	plain := w.lastLinkToken("ada@example.test", port.VerifyEmailMail)

	verify := command.NewVerifyEmailHandler(users{w}, w.mailing())
	for name, cmd := range map[string]command.VerifyEmailCommand{
		"empty token":      {AppID: w.app.ID()},
		"replaced token":   {AppID: w.app.ID(), Token: stale},
		"token of one app": {AppID: uuid.NewV7(), Token: plain},
	} {
		if _, err := verify.Handle(t.Context(), cmd); !errors.Is(err, user.ErrInvalidToken) {
			t.Errorf("%s: got %v, want ErrInvalidToken", name, err)
		}
	}
	if _, err := verify.Handle(t.Context(), command.VerifyEmailCommand{AppID: w.app.ID(), Token: plain}); err != nil {
		t.Fatal(err)
	}
	if !w.users[u.ID()].EmailVerified() {
		t.Fatal("the address was not verified")
	}
	if _, err := verify.Handle(t.Context(), command.VerifyEmailCommand{AppID: w.app.ID(), Token: plain}); !errors.Is(err, user.ErrInvalidToken) {
		t.Fatal("a token worked twice")
	}

	// Verified, disabled and unknown accounts get no mail.
	w.register("off@example.test", user.Disabled, false)
	sent := len(w.mail)
	for _, address := range []string{"ada@example.test", "off@example.test", "nobody@example.test"} {
		if _, err := resend.Handle(t.Context(), command.ResendVerificationEmailCommand{AppID: w.app.ID(), Email: address}); err != nil {
			t.Fatal(err)
		}
	}
	if len(w.mail) != sent {
		t.Fatal("mail went to an account that needs no verification")
	}
	if _, err := resend.Handle(t.Context(), command.ResendVerificationEmailCommand{AppID: w.app.ID(), Email: "nope"}); err == nil {
		t.Fatal("a malformed address was accepted")
	}
	w.fail["users.find"] = errors.New("database down")
	if _, err := resend.Handle(t.Context(), command.ResendVerificationEmailCommand{AppID: w.app.ID(), Email: "x@example.test"}); err == nil {
		t.Fatal("a lookup failure was hidden")
	}
}

func TestVerifyEmailTokenExpires(t *testing.T) {
	w := newWorld(t)
	w.register("ada@example.test", user.Active, false)
	m := w.mailing()
	if _, err := command.NewResendVerificationEmailHandler(users{w}, m).Handle(t.Context(),
		command.ResendVerificationEmailCommand{AppID: w.app.ID(), Email: "ada@example.test"}); err != nil {
		t.Fatal(err)
	}
	plain := w.lastLinkToken("ada@example.test", port.VerifyEmailMail)
	m.Clock = clock.Fixed(now.Add(25 * time.Hour))
	if _, err := command.NewVerifyEmailHandler(users{w}, m).Handle(t.Context(),
		command.VerifyEmailCommand{AppID: w.app.ID(), Token: plain}); !errors.Is(err, user.ErrInvalidToken) {
		t.Fatalf("got %v, want an expired token refused", err)
	}
}
