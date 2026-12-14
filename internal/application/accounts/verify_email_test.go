package accounts_test

import (
	"errors"
	"testing"
	"time"
	"uuid"

	"github.com/luminyra/ward/internal/application/accounts"
	"github.com/luminyra/ward/internal/domain/user"
)

func TestVerifyEmail(t *testing.T) {
	w := newWorld(t)
	u := w.register("ada@example.test", user.Active, false)
	resend := w.service()
	if err := resend.ResendVerificationEmail(t.Context(), w.app.ID(), "Ada@Example.test"); err != nil {
		t.Fatal(err)
	}
	stale := w.lastLinkToken(accounts.VerifyEmailMail)
	if err := resend.ResendVerificationEmail(t.Context(), w.app.ID(), "ada@example.test"); err != nil {
		t.Fatal(err)
	}
	plain := w.lastLinkToken(accounts.VerifyEmailMail)

	verify := w.service()
	for name, cmd := range map[string]struct {
		AppID uuid.UUID
		Token string
	}{
		"empty token":      {AppID: w.app.ID()},
		"replaced token":   {AppID: w.app.ID(), Token: stale},
		"token of one app": {AppID: w.other.ID(), Token: plain},
	} {
		if err := verify.VerifyEmail(t.Context(), cmd.AppID, cmd.Token); !errors.Is(err, user.ErrInvalidLinkToken) {
			t.Errorf("%s: got %v, want ErrInvalidToken", name, err)
		}
	}
	if err := verify.VerifyEmail(t.Context(), w.app.ID(), plain); err != nil {
		t.Fatal(err)
	}
	if !w.users[u.ID()].EmailVerified() {
		t.Fatal("the address was not verified")
	}
	if err := verify.VerifyEmail(t.Context(), w.app.ID(), plain); !errors.Is(err, user.ErrInvalidLinkToken) {
		t.Fatal("a token worked twice")
	}

	// Verified, disabled and unknown accounts get no mail.
	w.register("off@example.test", user.Disabled, false)
	sent := len(w.mail)
	for _, address := range []string{"ada@example.test", "off@example.test", "nobody@example.test"} {
		if err := resend.ResendVerificationEmail(t.Context(), w.app.ID(), address); err != nil {
			t.Fatal(err)
		}
	}
	if len(w.mail) != sent {
		t.Fatal("mail went to an account that needs no verification")
	}
	if err := resend.ResendVerificationEmail(t.Context(), w.app.ID(), "nope"); err == nil {
		t.Fatal("a malformed address was accepted")
	}
	w.fail["users.find"] = errors.New("database down")
	if err := resend.ResendVerificationEmail(t.Context(), w.app.ID(), "x@example.test"); err == nil {
		t.Fatal("a lookup failure was hidden")
	}
}

func TestVerifyEmailTokenExpires(t *testing.T) {
	w := newWorld(t)
	w.register("ada@example.test", user.Active, false)
	if err := w.service().ResendVerificationEmail(t.Context(), w.app.ID(), "ada@example.test"); err != nil {
		t.Fatal(err)
	}
	plain := w.lastLinkToken(accounts.VerifyEmailMail)
	if err := w.serviceAt(now.Add(25*time.Hour)).VerifyEmail(t.Context(), w.app.ID(), plain); !errors.Is(err, user.ErrInvalidLinkToken) {
		t.Fatalf("got %v, want an expired token refused", err)
	}
}
