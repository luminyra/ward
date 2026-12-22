package accounts_test

import (
	"context"
	"encoding/base32"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"
	"uuid"

	"github.com/luminyra/veto"
	"github.com/luminyra/ward/internal/application/accounts"
	"github.com/luminyra/ward/internal/domain/activity"
	"github.com/luminyra/ward/internal/domain/factor"
	"github.com/luminyra/ward/internal/domain/factor/factortest"
	"github.com/luminyra/ward/internal/domain/session"
	"github.com/luminyra/ward/internal/domain/user"
)

// shown is what an authenticator enrolled with e shows now.
func shown(t *testing.T, e accounts.Enrollment) string {
	t.Helper()
	secret, err := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(e.Secret)
	if err != nil {
		t.Fatal(err)
	}
	return factortest.Code(secret, now)
}

func TestTOTP(t *testing.T) {
	w := newWorld(t)
	ada, who := w.signedIn()
	s := w.service()
	if status, err := s.FactorStatus(t.Context(), who); err != nil || status.TOTP {
		t.Fatalf("got %+v, %v", status, err)
	}

	e, err := s.EnrollTOTP(t.Context(), who, "old password")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(e.URI, "otpauth://totp/Shop:ada@example.test?") || !strings.Contains(e.URI, "secret="+e.Secret) {
		t.Fatalf("got %s", e.URI)
	}
	// Nothing is on until a code shows that the authenticator has the secret.
	if status, _ := s.FactorStatus(t.Context(), who); status.TOTP || len(w.mail) != 0 {
		t.Fatalf("on already: %+v", status)
	}
	if _, err := s.ConfirmTOTP(t.Context(), who, "nope"); !errors.Is(err, factor.ErrInvalidCode) {
		t.Fatalf("a wrong code: %v", err)
	}
	code := shown(t, e)
	waiting := factor.NewPending(uuid.NewV7(), w.app.ID(), ada.ID(), ada.PasswordHash(), session.Device{}, now)
	if err := w.factors.Pending().Add(t.Context(), waiting); err != nil {
		t.Fatal(err)
	}
	codes, err := s.ConfirmTOTP(t.Context(), who, code[:3]+" "+code[3:])
	if err != nil || len(codes) != 10 {
		t.Fatalf("got %v, %v", codes, err)
	}
	// No other session was asked for the factor, so they end.
	if !slices.Equal(w.ended, []uuid.UUID{ada.ID()}) || w.kept != who.SessionID || w.reason != session.TwoFactorEnabled ||
		len(w.factors.Waiting) != 0 {
		t.Fatalf("ended %v but %v for %s", w.ended, w.kept, w.reason)
	}
	status, err := s.FactorStatus(t.Context(), who)
	if err != nil || status != (accounts.FactorStatus{TOTP: true, RecoveryCodes: 10}) {
		t.Fatalf("got %+v, %v", status, err)
	}
	if _, err := s.EnrollTOTP(t.Context(), who, "old password"); !errors.Is(err, factor.ErrEnrolled) {
		t.Errorf("enrolling again: %v", err)
	}
	if _, err := s.ConfirmTOTP(t.Context(), who, code); !errors.Is(err, factor.ErrEnrolled) {
		t.Errorf("confirming again: %v", err)
	}

	replaced, err := s.RegenerateRecoveryCodes(t.Context(), who, "old password")
	if err != nil || len(replaced) != 10 || slices.Equal(replaced, codes) {
		t.Fatalf("got %v, %v", replaced, err)
	}
	if err := s.DisableTOTP(t.Context(), who, "old password"); err != nil {
		t.Fatal(err)
	}
	if len(w.factors.TOTPs) != 0 || len(w.factors.Codes) != 0 {
		t.Fatal("the factor stayed")
	}
	if err := s.DisableTOTP(t.Context(), who, "old password"); !errors.Is(err, factor.ErrNotEnrolled) {
		t.Errorf("turning off what is off: %v", err)
	}
	if _, err := s.RegenerateRecoveryCodes(t.Context(), who, "old password"); !errors.Is(err, factor.ErrNotEnrolled) {
		t.Errorf("codes without a factor: %v", err)
	}
	want := []activity.Kind{activity.TOTPEnabled, activity.RecoveryCodesRegenerated, activity.TOTPDisabled}
	if got := w.happened(); !slices.Equal(got, want) {
		t.Errorf("recorded %v, want %v", got, want)
	}
	mailed := make([]accounts.Template, len(w.mail))
	for i, m := range w.mail {
		mailed[i] = m.Template
		if m.To != ada.Email().String() {
			t.Errorf("mailed %s", m.To)
		}
	}
	if !slices.Equal(mailed, []accounts.Template{accounts.TwoFactorEnabledMail, accounts.TwoFactorDisabledMail}) {
		t.Errorf("mailed %v", mailed)
	}
}

// An account without an address, number or username, as of a user who signs in
// at an identity provider, is listed by its ID.
func TestTOTPWithoutAHandle(t *testing.T) {
	w := newWorld(t)
	who := w.signedInByName(t, "ada")
	u := user.Restore(who.UserID, w.app.PoolID(), nil, "", "hashed:old password", user.Active, now)
	w.users[u.ID()] = u
	e, err := w.service().EnrollTOTP(t.Context(), who, "old password")
	if err != nil || !strings.HasPrefix(e.URI, "otpauth://totp/Shop:"+u.ID().String()+"?") {
		t.Fatalf("got %s, %v", e.URI, err)
	}
}

// Every change to a factor is confirmed by the account's owner.
func TestTOTPRefusals(t *testing.T) {
	w := newWorld(t)
	_, who := w.signedIn()
	s := w.service()
	changes := map[string]func(context.Context, session.Identity, string) error{
		"enroll": func(ctx context.Context, who session.Identity, password string) error {
			_, err := s.EnrollTOTP(ctx, who, password)
			return err
		},
		"disable": s.DisableTOTP,
		"regenerate": func(ctx context.Context, who session.Identity, password string) error {
			_, err := s.RegenerateRecoveryCodes(ctx, who, password)
			return err
		},
	}
	stranger := session.Identity{AppID: who.AppID, UserID: uuid.NewV7(), SessionID: who.SessionID}
	for name, change := range changes {
		err := change(t.Context(), who, "")
		if _, ok := errors.AsType[*veto.Error](err); !ok {
			t.Errorf("%s without a password: %v", name, err)
		}
		if err := change(t.Context(), who, "wrong password"); !errors.Is(err, user.ErrWrongPassword) {
			t.Errorf("%s with a wrong password: %v", name, err)
		}
		if err := change(t.Context(), stranger, "old password"); !errors.Is(err, user.ErrNotFound) {
			t.Errorf("%s by no one: %v", name, err)
		}
		w.fail["apps.get"] = errors.New("database down")
		if err := change(t.Context(), who, "old password"); name != "regenerate" && !errors.Is(err, w.fail["apps.get"]) {
			t.Errorf("%s: got %v", name, err)
		}
		delete(w.fail, "apps.get")
	}
	_, err := s.ConfirmTOTP(t.Context(), who, "")
	if _, ok := errors.AsType[*veto.Error](err); !ok {
		t.Errorf("no code: %v", err)
	}
	if _, err := s.ConfirmTOTP(t.Context(), who, "123456"); !errors.Is(err, factor.ErrNotEnrolled) {
		t.Errorf("before enrolling: %v", err)
	}
	if _, err := s.ConfirmTOTP(t.Context(), stranger, "123456"); !errors.Is(err, user.ErrNotFound) {
		t.Errorf("by no one: %v", err)
	}
	if len(w.factors.TOTPs) != 0 {
		t.Fatal("something was enrolled")
	}

	w.factors.Err = errors.New("database down")
	if _, err := s.FactorStatus(t.Context(), who); !errors.Is(err, w.factors.Err) {
		t.Errorf("status: got %v", err)
	}
	for name, change := range changes {
		if err := change(t.Context(), who, "old password"); !errors.Is(err, w.factors.Err) {
			t.Errorf("%s: got %v", name, err)
		}
	}
}

// What fails once the factor is changed takes the change back.
func TestTOTPChangesRollBack(t *testing.T) {
	for _, failing := range []string{"events", "mail", "sessions"} {
		w := newWorld(t)
		_, who := w.signedIn()
		s := w.service()
		e, err := s.EnrollTOTP(t.Context(), who, "old password")
		if err != nil {
			t.Fatal(err)
		}
		w.fail[failing] = errors.New("database down")
		if _, err := s.ConfirmTOTP(t.Context(), who, shown(t, e)); !errors.Is(err, w.fail[failing]) {
			t.Fatalf("%s: got %v", failing, err)
		}
		if status, _ := s.FactorStatus(t.Context(), who); status.TOTP {
			t.Errorf("%s failed, and the factor is on", failing)
		}
		delete(w.fail, failing)
		if _, err := s.ConfirmTOTP(t.Context(), who, shown(t, e)); err != nil {
			t.Fatalf("%s: the code was used up: %v", failing, err)
		}
		if failing == "sessions" {
			continue
		}
		w.fail[failing] = errors.New("database down")
		if err := s.DisableTOTP(t.Context(), who, "old password"); !errors.Is(err, w.fail[failing]) {
			t.Fatalf("%s: got %v", failing, err)
		}
		if _, err := s.RegenerateRecoveryCodes(t.Context(), who, "old password"); failing == "events" && !errors.Is(err, w.fail[failing]) {
			t.Fatalf("%s: got %v", failing, err)
		}
		if status, _ := s.FactorStatus(t.Context(), who); !status.TOTP {
			t.Errorf("%s failed, and the factor is gone", failing)
		}
	}
}

// Whoever made an account with an address or number they have not proven may
// not add a way in that would outlast its owner taking it.
func TestTOTPNeedsAProvenAccount(t *testing.T) {
	phone, err := user.ParsePhone("+8613800138000")
	if err != nil {
		t.Fatal(err)
	}
	address := user.RestoreEmail("ada@example.test").Identifier()
	proven := now
	for name, tc := range map[string]struct {
		claims []user.Claim
		want   error
	}{
		"an unproven address":                    {[]user.Claim{{Identifier: address}}, user.ErrEmailUnverified},
		"an unproven address by a proven phone":  {[]user.Claim{{Identifier: address}, {Identifier: phone, VerifiedAt: &proven}}, user.ErrEmailUnverified},
		"an unproven number":                     {[]user.Claim{{Identifier: phone}}, user.ErrPhoneUnverified},
		"an unproven number by a proven address": {[]user.Claim{{Identifier: address, VerifiedAt: &proven}, {Identifier: phone}}, nil},
		"a username alone":                       {nil, nil},
	} {
		w := newWorld(t)
		who := w.signedInByName(t, "countess")
		u := w.users[who.UserID]
		w.users[u.ID()] = user.Restore(u.ID(), u.PoolID(), append(u.Claims(), tc.claims...), "", u.PasswordHash(), user.Active, now)
		if _, err := w.service().EnrollTOTP(t.Context(), who, "old password"); !errors.Is(err, tc.want) {
			t.Errorf("%s: got %v, want %v", name, err, tc.want)
		}
	}

	// Nor one who enrolled before the account came to such an address.
	w := newWorld(t)
	u, who := w.signedIn()
	e, err := w.service().EnrollTOTP(t.Context(), who, "old password")
	if err != nil {
		t.Fatal(err)
	}
	w.users[u.ID()] = user.Restore(u.ID(), u.PoolID(), []user.Claim{{Identifier: u.Handle()}}, "", u.PasswordHash(), user.Active, now)
	if _, err := w.service().ConfirmTOTP(t.Context(), who, shown(t, e)); !errors.Is(err, user.ErrEmailUnverified) {
		t.Fatalf("got %v", err)
	}
}

// An enrolment left unconfirmed does not wait for ever, and each entry counts
// as a guess at the account.
func TestConfirmTOTPIsBounded(t *testing.T) {
	w := newWorld(t)
	_, who := w.signedIn()
	e, err := w.service().EnrollTOTP(t.Context(), who, "old password")
	if err != nil {
		t.Fatal(err)
	}
	late := now.Add(factor.EnrollmentLifetime)
	secret, err := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(e.Secret)
	if err != nil {
		t.Fatal(err)
	}
	w.open[who.SessionID] = session.Restore(who.SessionID, who.AppID, who.UserID, now, late.Add(time.Hour), nil, [32]byte{}, late.Add(time.Hour))
	if _, err := w.serviceAt(late).ConfirmTOTP(t.Context(), who, factortest.Code(secret, late)); !errors.Is(err, factor.ErrNotEnrolled) {
		t.Fatalf("got %v", err)
	}
	w.fail["guesses"] = errors.New("too many")
	if _, err := w.service().ConfirmTOTP(t.Context(), who, shown(t, e)); !errors.Is(err, w.fail["guesses"]) {
		t.Fatalf("got %v", err)
	}
}

func TestResetFactors(t *testing.T) {
	w := newWorld(t)
	ada, _ := w.signedIn()
	o := w.operator()
	// Nothing to reset is no fault.
	if _, err := o.ResetFactors(t.Context(), w.app.ID(), ada.ID()); err != nil || len(w.events) != 0 {
		t.Fatalf("got %v, recording %v", err, w.happened())
	}
	w.factors.Enroll(ada.ID(), now)
	w.fail["mail"] = errors.New("database down")
	if _, err := o.ResetFactors(t.Context(), w.app.ID(), ada.ID()); !errors.Is(err, w.fail["mail"]) || len(w.factors.TOTPs) != 1 {
		t.Fatalf("a mail that cannot be queued: %v", err)
	}
	delete(w.fail, "mail")
	got, err := o.ResetFactors(t.Context(), w.app.ID(), ada.ID())
	if err != nil || got.ID() != ada.ID() || len(w.factors.TOTPs) != 0 || len(w.factors.Codes) != 0 {
		t.Fatalf("got %v", err)
	}
	if !slices.Equal(w.happened(), []activity.Kind{activity.FactorsReset}) || len(w.ended) != 0 {
		t.Errorf("recorded %v, ended %v", w.happened(), w.ended)
	}
	if len(w.mail) != 1 || w.mail[0].Template != accounts.TwoFactorDisabledMail {
		t.Errorf("mailed %+v", w.mail)
	}
	if _, err := o.ResetFactors(t.Context(), w.other.ID(), ada.ID()); !errors.Is(err, user.ErrNotFound) {
		t.Errorf("another pool's user: %v", err)
	}
	w.factors.Err = errors.New("database down")
	if _, err := o.ResetFactors(t.Context(), w.app.ID(), ada.ID()); !errors.Is(err, w.factors.Err) {
		t.Errorf("got %v", err)
	}
}
