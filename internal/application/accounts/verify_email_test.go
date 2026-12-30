package accounts_test

import (
	"errors"
	"slices"
	"testing"
	"time"
	"uuid"

	"github.com/luminyra/ward/internal/application/accounts"
	"github.com/luminyra/ward/internal/domain/activity"
	"github.com/luminyra/ward/internal/domain/session"
	"github.com/luminyra/ward/internal/domain/user"
)

func verification(appID uuid.UUID, token, password string) accounts.EmailVerification {
	return accounts.EmailVerification{AppID: appID, Token: token, Password: password}
}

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
		if err := verify.VerifyEmail(t.Context(), verification(cmd.AppID, cmd.Token, "old password")); !errors.Is(err, user.ErrInvalidLinkToken) {
			t.Errorf("%s: got %v, want ErrInvalidToken", name, err)
		}
	}
	if err := verify.VerifyEmail(t.Context(), verification(w.app.ID(), plain, "old password")); err != nil {
		t.Fatal(err)
	}
	if !w.users[u.ID()].EmailVerified() {
		t.Fatal("the address was not verified")
	}
	if err := verify.VerifyEmail(t.Context(), verification(w.app.ID(), plain, "old password")); !errors.Is(err, user.ErrInvalidLinkToken) {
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
	if err := w.serviceAt(now.Add(25*time.Hour)).VerifyEmail(t.Context(), verification(w.app.ID(), plain, "old password")); !errors.Is(err, user.ErrInvalidLinkToken) {
		t.Fatalf("got %v, want an expired token refused", err)
	}
}

// The link proves the mailbox alone: an account with a password also takes the
// password or a session of its own, or loses what someone else may have set.
func TestVerifyEmailAsksWhoseTheAccountIs(t *testing.T) {
	number, err := user.ParsePhone("+14155550123")
	if err != nil {
		t.Fatal(err)
	}
	setup := func(t *testing.T, change func(*user.User)) (*world, *user.User, string) {
		w := newWorld(t)
		u := w.register("ada@example.test", user.Active, false)
		if change != nil {
			change(u)
		}
		if err := w.service().ResendVerificationEmail(t.Context(), w.app.ID(), "ada@example.test"); err != nil {
			t.Fatal(err)
		}
		return w, u, w.lastLinkToken(accounts.VerifyEmailMail)
	}
	verify := func(t *testing.T, w *world, v accounts.EmailVerification) error {
		return w.service().VerifyEmail(t.Context(), v)
	}

	w, u, plain := setup(t, nil)
	other := verification(w.app.ID(), plain, "")
	other.SignedInAs = uuid.NewV7()
	for name, v := range map[string]accounts.EmailVerification{"no password": verification(w.app.ID(), plain, ""), "another's session": other} {
		if err := verify(t, w, v); !slices.Equal(reasonsOf(err), []string{"password:REQUIRED"}) {
			t.Errorf("%s: got %v", name, err)
		}
	}
	if err := verify(t, w, verification(w.app.ID(), plain, "wrong")); !errors.Is(err, user.ErrWrongPassword) || len(w.guessed) != 1 {
		t.Errorf("a wrong password: got %v, %d guesses", err, len(w.guessed))
	}
	if w.users[u.ID()].EmailVerified() || len(w.tokens) != 1 {
		t.Fatal("a refused link verified the address or was used up")
	}
	own := verification(w.app.ID(), plain, "")
	own.SignedInAs = u.ID()
	if err := verify(t, w, own); err != nil {
		t.Fatal(err)
	}
	if got := w.users[u.ID()]; !got.EmailVerified() || !got.HasPassword() || len(w.ended) != 0 {
		t.Fatal("its own user's link changed more than the address")
	}

	// Whoever did not set the password takes the account without it.
	w, u, plain = setup(t, nil)
	discard := verification(w.app.ID(), plain, "")
	discard.Discard = true
	if err := verify(t, w, discard); err != nil {
		t.Fatal(err)
	}
	if got := w.users[u.ID()]; !got.EmailVerified() || got.HasPassword() || !slices.Equal(w.ended, []uuid.UUID{u.ID()}) || w.reason != session.PasswordRemoved || len(w.tokens) != 0 {
		t.Fatalf("the earlier credentials stayed: password %v, sessions ended %v", got.HasPassword(), w.ended)
	}
	if want := []activity.Kind{activity.EmailVerified, activity.PasswordRemoved}; !slices.Equal(w.happened(), want) {
		t.Fatalf("recorded %v, want %v", w.happened(), want)
	}

	// An address beside a proven number may be the mistake.
	w, u, plain = setup(t, func(u *user.User) {
		*u = *user.Restore(u.ID(), u.PoolID(), append(u.Claims(), user.Claim{Identifier: number, VerifiedAt: &now}), "", u.PasswordHash(), user.Active, now)
	})
	discard = verification(w.app.ID(), plain, "")
	discard.Discard = true
	if err := verify(t, w, discard); !slices.Equal(reasonsOf(err), []string{"password:REQUIRED"}) || !w.users[u.ID()].HasPassword() {
		t.Fatalf("the owner of a proven number lost the account: %v", err)
	}

	// One without a password has nothing to ask for.
	w, u, plain = setup(t, func(u *user.User) {
		*u = *user.Restore(u.ID(), u.PoolID(), u.Claims(), "", "", user.Active, now)
	})
	if err := verify(t, w, verification(w.app.ID(), plain, "")); err != nil || !w.users[u.ID()].EmailVerified() {
		t.Fatalf("an account without a password: %v", err)
	}

	// A password changed while this one was checked counts.
	w, u, plain = setup(t, nil)
	w.onHash = func() {
		w.onHash = nil
		if err := (users{w}).Update(t.Context(), u.ID(), func(u *user.User) error { return u.ChangePassword("hashed:new") }); err != nil {
			t.Error(err)
		}
	}
	if err := verify(t, w, verification(w.app.ID(), plain, "old password")); !errors.Is(err, user.ErrWrongPassword) || len(w.tokens) != 1 {
		t.Fatalf("got %v", err)
	}
}
