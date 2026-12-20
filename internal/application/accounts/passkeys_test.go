package accounts_test

import (
	"errors"
	"slices"
	"testing"
	"uuid"

	"github.com/luminyra/veto"
	"github.com/luminyra/ward/internal/application/accounts"
	"github.com/luminyra/ward/internal/domain/activity"
	"github.com/luminyra/ward/internal/domain/app"
	"github.com/luminyra/ward/internal/domain/passkey"
	"github.com/luminyra/ward/internal/domain/passkey/passkeytest"
	"github.com/luminyra/ward/internal/domain/session"
	"github.com/luminyra/ward/internal/domain/user"
)

// withPasskeys turns passkeys of example.com on in the world's app.
func (w *world) withPasskeys(t *testing.T) *passkeytest.Authenticator {
	t.Helper()
	if err := w.app.SetPasskeys("example.com", nil); err != nil {
		t.Fatal(err)
	}
	return passkeytest.New("https://example.com")
}

// answered asks for a passkey as who and returns the device's answer.
func (w *world) answered(t *testing.T, who session.Identity, device *passkeytest.Authenticator) accounts.NewPasskey {
	t.Helper()
	r, err := w.service().BeginPasskey(t.Context(), who, "old password")
	if err != nil {
		t.Fatal(err)
	}
	return accounts.NewPasskey{ChallengeID: r.ChallengeID.String(), Credential: device.Register(r.Options), Name: " phone "}
}

func TestPasskeys(t *testing.T) {
	w := newWorld(t)
	_, who := w.signedIn()
	device := w.withPasskeys(t)
	s := w.service()

	n := w.answered(t, who, device)
	made, err := s.CreatePasskey(t.Context(), who, n)
	if err != nil {
		t.Fatal(err)
	}
	if made.Name() != "phone" || made.UserID() != who.UserID || made.RPID() != "example.com" {
		t.Fatalf("made %+v", made)
	}
	// An answer works once.
	if _, err := s.CreatePasskey(t.Context(), who, n); !errors.Is(err, passkey.ErrNoChallenge) {
		t.Errorf("again: %v", err)
	}
	if _, err := s.CreatePasskey(t.Context(), who, w.answered(t, who, device)); !errors.Is(err, passkey.ErrExists) {
		t.Errorf("the same passkey: %v", err)
	}
	have, err := s.ListPasskeys(t.Context(), who)
	if err != nil || len(have) != 1 || have[0].ID() != made.ID() {
		t.Fatalf("got %v, %v", have, err)
	}

	for name, id := range map[string]string{"malformed": "nope", "unknown": uuid.NewV7().String()} {
		if err := s.DeletePasskey(t.Context(), who, id, "old password"); !errors.Is(err, passkey.ErrNotFound) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if err := s.DeletePasskey(t.Context(), who, made.ID().String(), "wrong password"); !errors.Is(err, user.ErrWrongPassword) {
		t.Errorf("a wrong password: %v", err)
	}
	if err := s.DeletePasskey(t.Context(), who, made.ID().String(), "old password"); err != nil || len(w.passkeys.Keys) != 0 {
		t.Fatalf("delete: %v", err)
	}
	if got := w.happened(); !slices.Equal(got, []activity.Kind{activity.PasskeyAdded, activity.PasswordRejected, activity.PasskeyRemoved}) {
		t.Errorf("recorded %v", got)
	}
	want := []string{"passkey_added ada@example.test", "passkey_removed ada@example.test"}
	if got := w.sent(); !slices.Equal(got, want) {
		t.Errorf("mailed %v", got)
	}
}

func TestPasskeyRefusals(t *testing.T) {
	w := newWorld(t)
	_, who := w.signedIn()
	s := w.service()
	if _, err := s.BeginPasskey(t.Context(), who, "old password"); !errors.Is(err, app.ErrMethodDisabled) {
		t.Errorf("begin while off: %v", err)
	}
	n := accounts.NewPasskey{ChallengeID: uuid.NewV7().String(), Credential: []byte("{}")}
	if _, err := s.CreatePasskey(t.Context(), who, n); !errors.Is(err, app.ErrMethodDisabled) {
		t.Errorf("create while off: %v", err)
	}
	device := w.withPasskeys(t)
	_, err := s.BeginPasskey(t.Context(), who, "")
	if _, ok := errors.AsType[*veto.Error](err); !ok {
		t.Errorf("without a password: %v", err)
	}
	if _, err := s.BeginPasskey(t.Context(), who, "wrong password"); !errors.Is(err, user.ErrWrongPassword) {
		t.Errorf("with a wrong password: %v", err)
	}
	_, err = s.CreatePasskey(t.Context(), who, accounts.NewPasskey{})
	if invalid, ok := errors.AsType[*veto.Error](err); !ok || len(invalid.Violations) != 2 {
		t.Errorf("nothing given: %v", err)
	}
	for name, id := range map[string]string{"malformed": "nope", "unknown": uuid.NewV7().String()} {
		n.ChallengeID = id
		if _, err := s.CreatePasskey(t.Context(), who, n); !errors.Is(err, passkey.ErrNoChallenge) {
			t.Errorf("%s challenge: %v", name, err)
		}
	}
	// A challenge is for the session that asked alone.
	other := who
	other.SessionID = uuid.NewV7()
	w.open[other.SessionID] = w.open[who.SessionID]
	if _, err := s.CreatePasskey(t.Context(), other, w.answered(t, who, device)); !errors.Is(err, passkey.ErrNoChallenge) {
		t.Errorf("another session: %v", err)
	}
	bad := w.answered(t, who, device)
	bad.Credential = []byte("{}")
	if _, err := s.CreatePasskey(t.Context(), who, bad); !errors.Is(err, passkey.ErrInvalid) {
		t.Errorf("garbage: %v", err)
	}

	for range passkey.MaxPerUser {
		if _, err := s.CreatePasskey(t.Context(), who, w.answered(t, who, passkeytest.New("https://example.com"))); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.BeginPasskey(t.Context(), who, "old password"); !errors.Is(err, passkey.ErrTooMany) {
		t.Errorf("one too many: %v", err)
	}
}

// One who may not own the account yet makes no passkey of it.
func TestPasskeyNeedsAProvenAccount(t *testing.T) {
	w := newWorld(t)
	w.withPasskeys(t)
	u := w.register("eve@example.test", user.Active, false)
	_, signed := w.signedIn()
	signed.UserID = u.ID()
	if _, err := w.service().BeginPasskey(t.Context(), signed, "old password"); !errors.Is(err, user.ErrEmailUnverified) {
		t.Errorf("got %v", err)
	}
}

func TestPasskeyFailures(t *testing.T) {
	w := newWorld(t)
	_, who := w.signedIn()
	device := w.withPasskeys(t)
	s := w.service()
	made, err := s.CreatePasskey(t.Context(), who, w.answered(t, who, device))
	if err != nil {
		t.Fatal(err)
	}
	id := made.ID().String()

	down := errors.New("database down")
	for _, op := range []string{"apps.get", "users.lock", "events", "mail"} {
		n := w.answered(t, who, passkeytest.New("https://example.com"))
		w.fail[op] = down
		if _, err := s.CreatePasskey(t.Context(), who, n); !errors.Is(err, down) {
			t.Errorf("create with %s failing: %v", op, err)
		}
		if err := s.DeletePasskey(t.Context(), who, id, "old password"); !errors.Is(err, down) {
			t.Errorf("delete with %s failing: %v", op, err)
		}
		delete(w.fail, op)
	}
	// Nothing of a failed change stayed.
	if len(w.passkeys.Keys) != 1 {
		t.Fatalf("%d passkeys", len(w.passkeys.Keys))
	}

	n := w.answered(t, who, passkeytest.New("https://example.com"))
	w.passkeys.Err = down
	if _, err := s.CreatePasskey(t.Context(), who, n); !errors.Is(err, down) {
		t.Errorf("create: %v", err)
	}
	if _, err := s.BeginPasskey(t.Context(), who, "old password"); !errors.Is(err, down) {
		t.Errorf("begin: %v", err)
	}
	if err := s.DeletePasskey(t.Context(), who, id, "old password"); !errors.Is(err, down) {
		t.Errorf("delete: %v", err)
	}
}

func TestResetFactorsRemovesPasskeys(t *testing.T) {
	w := newWorld(t)
	ada, who := w.signedIn()
	device := w.withPasskeys(t)
	if _, err := w.service().CreatePasskey(t.Context(), who, w.answered(t, who, device)); err != nil {
		t.Fatal(err)
	}
	w.mail, w.events = nil, nil

	w.passkeys.Err = errors.New("database down")
	if _, err := w.operator().ResetFactors(t.Context(), w.app.ID(), ada.ID()); !errors.Is(err, w.passkeys.Err) {
		t.Fatalf("got %v", err)
	}
	w.passkeys.Err = nil
	w.factors.Enroll(ada.ID(), now)
	if _, err := w.operator().ResetFactors(t.Context(), w.app.ID(), ada.ID()); err != nil {
		t.Fatal(err)
	}
	if len(w.passkeys.Keys) != 0 || len(w.factors.TOTPs) != 0 {
		t.Fatal("a factor stayed")
	}
	want := []string{"two_factor_disabled ada@example.test", "passkey_removed ada@example.test"}
	if got := w.sent(); !slices.Equal(got, want) {
		t.Errorf("mailed %v", got)
	}
	if got := w.happened(); !slices.Equal(got, []activity.Kind{activity.FactorsReset}) {
		t.Errorf("recorded %v", got)
	}
}
