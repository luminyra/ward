package accounts_test

import (
	"context"
	"crypto/sha256"
	"errors"
	"testing"
	"time"
	"uuid"

	"github.com/luminyra/veto"
	"github.com/luminyra/ward/internal/application/accounts"
	"github.com/luminyra/ward/internal/application/codes"
	"github.com/luminyra/ward/internal/domain/activity"
	"github.com/luminyra/ward/internal/domain/app"
	"github.com/luminyra/ward/internal/domain/challenge"
	"github.com/luminyra/ward/internal/domain/session"
	"github.com/luminyra/ward/internal/domain/user"
	"github.com/luminyra/ward/pkg/clock"
)

// phones is the world's account service able to text codes.
type phones struct {
	*world
	sent    map[uuid.UUID]*challenge.Challenge
	texts   []codes.Message
	noTexts bool
}

// newPhones is a world whose app signs in by code, and so may text.
func newPhones(t *testing.T) *phones {
	p := &phones{world: newWorld(t), sent: map[uuid.UUID]*challenge.Challenge{}}
	if err := p.app.SetSignIn([]app.Method{app.Password, app.Code}); err != nil {
		t.Fatal(err)
	}
	return p
}

func (p *phones) serviceAt(at time.Time) *accounts.Service {
	s := p.world.serviceAt(at)
	sender := &codes.Service{
		Challenges: p, Mail: p, Text: p, Sends: throttle{p.world}, Texts: p, Guesses: throttle{p.world}, Tx: p.world, Clock: clock.Fixed(at),
	}
	if p.noTexts {
		sender.Text = nil
	}
	s.Codes = sender
	return s
}

func (p *phones) service() *accounts.Service { return p.serviceAt(now) }

func (p *phones) Add(_ context.Context, c *challenge.Challenge) error {
	p.sent[c.ID()] = c
	return nil
}

func (p *phones) Find(_ context.Context, appID, id uuid.UUID) (*challenge.Challenge, error) {
	c, ok := p.sent[id]
	if !ok || c.AppID() != appID {
		return nil, challenge.ErrInvalidCode
	}
	return c, nil
}

// Allow lets every text through.
func (p *phones) Allow(context.Context, uuid.UUID, uuid.UUID) error { return nil }

func (p *phones) Use(_ context.Context, appID, id uuid.UUID, fn func(*challenge.Challenge) error) (*challenge.Challenge, error) {
	c, ok := p.sent[id]
	if !ok || c.AppID() != appID {
		return nil, challenge.ErrInvalidCode
	}
	if err := fn(c); err != nil {
		return nil, err
	}
	delete(p.sent, id)
	return c, nil
}

func (p *phones) SendCode(_ context.Context, m codes.Message) error {
	p.texts = append(p.texts, m)
	return nil
}

// ask texts a code to number for who, and returns what confirms it.
func (p *phones) ask(t *testing.T, who session.Identity, number string) (challengeID, code string) {
	t.Helper()
	sent, err := p.service().ChangePhone(t.Context(), who, accounts.PhoneChange{Phone: number, Password: "old password"})
	if err != nil {
		t.Fatal(err)
	}
	return sent.ChallengeID.String(), p.texts[len(p.texts)-1].Code
}

func TestChangePhone(t *testing.T) {
	p := newPhones(t)
	ada, who := p.signedIn()
	id, code := p.ask(t, who, "+8613800138000")
	if to := p.texts[0].To.String(); to != "+8613800138000" || p.users[ada.ID()].Phone() != "" {
		t.Fatalf("texted %s, and the number is %q before the code", to, p.users[ada.ID()].Phone())
	}

	if _, err := p.service().ConfirmPhoneChange(t.Context(), who, id, "x"); !errors.Is(err, challenge.ErrInvalidCode) {
		t.Fatalf("a wrong code: %v", err)
	}
	changed, err := p.service().ConfirmPhoneChange(t.Context(), who, id, code)
	if err != nil || changed.Phone() != "+8613800138000" || !p.users[ada.ID()].PhoneVerified() {
		t.Fatalf("got %v", err)
	}
	if kind := p.events[len(p.events)-1].Kind; kind != activity.PhoneChanged {
		t.Errorf("recorded %s", kind)
	}
	if _, err := p.service().ConfirmPhoneChange(t.Context(), who, id, code); !errors.Is(err, challenge.ErrInvalidCode) {
		t.Fatalf("a code used twice: %v", err)
	}
	_, err = p.service().ChangePhone(t.Context(), who, accounts.PhoneChange{Phone: "+8613800138000", Password: "old password"})
	if invalid, ok := errors.AsType[*veto.Error](err); !ok || invalid.Violations[0].Reason != "SAME_PHONE" {
		t.Fatalf("the number it has: %v", err)
	}
}

func TestChangePhoneRefusals(t *testing.T) {
	p := newPhones(t)
	_, who := p.signedIn()
	_, err := p.service().ChangePhone(t.Context(), who, accounts.PhoneChange{Phone: "12"})
	if invalid, ok := errors.AsType[*veto.Error](err); !ok || len(invalid.Violations) != 2 {
		t.Errorf("nothing usable: %v", err)
	}
	change := accounts.PhoneChange{Phone: "+8613800138000", Password: "wrong password"}
	if _, err := p.service().ChangePhone(t.Context(), who, change); !errors.Is(err, user.ErrWrongPassword) {
		t.Errorf("a wrong password: %v", err)
	}
	change.Password = "old password"
	p.noTexts = true
	if _, err := p.service().ChangePhone(t.Context(), who, change); !errors.Is(err, codes.ErrNoTexts) {
		t.Errorf("no way to text: %v", err)
	}
	p.noTexts = false
	for _, op := range []string{"apps.get"} {
		p.fail[op] = errors.New("down")
		if _, err := p.service().ChangePhone(t.Context(), who, change); !errors.Is(err, p.fail[op]) {
			t.Errorf("%s: %v", op, err)
		}
		delete(p.fail, op)
	}
	if len(p.texts) != 0 {
		t.Fatalf("texted %v", p.texts)
	}

	_, err = p.service().ConfirmPhoneChange(t.Context(), who, "", "")
	if invalid, ok := errors.AsType[*veto.Error](err); !ok || len(invalid.Violations) != 2 {
		t.Errorf("nothing to check: %v", err)
	}
	id, code := p.ask(t, who, change.Phone)
	stranger := who
	stranger.UserID = uuid.NewV7()
	if _, err := p.service().ConfirmPhoneChange(t.Context(), stranger, id, code); !errors.Is(err, challenge.ErrInvalidCode) {
		t.Errorf("another user's code: %v", err)
	}
}

// A taken number is reported only to whoever receives its code.
func TestChangePhoneToATakenNumber(t *testing.T) {
	p := newPhones(t)
	_, who := p.signedIn()
	number, err := user.ParsePhone("+8613800138000")
	if err != nil {
		t.Fatal(err)
	}
	other := user.Restore(uuid.NewV7(), p.app.PoolID(), []user.Claim{{Identifier: number}}, "", "hash", user.Active, now)
	p.users[other.ID()] = other

	id, code := p.ask(t, who, number.String())
	if _, err := p.service().ConfirmPhoneChange(t.Context(), who, id, code); !errors.Is(err, user.ErrPhoneTaken) {
		t.Fatalf("got %v", err)
	}
}

// An account without a password confirms by having signed in lately.
func TestWithoutAPassword(t *testing.T) {
	passwordless := func(t *testing.T) (*phones, session.Identity) {
		t.Helper()
		p := newPhones(t)
		email := user.RestoreEmail("ada@example.test").Identifier()
		at := now
		u := user.Restore(uuid.NewV7(), p.app.PoolID(), []user.Claim{{Identifier: email, VerifiedAt: &at}}, "", "", user.Active, now)
		p.users[u.ID()] = u
		who := session.Identity{AppID: p.app.ID(), UserID: u.ID(), SessionID: uuid.NewV7()}
		p.open[who.SessionID] = session.Restore(who.SessionID, who.AppID, who.UserID, now, now.Add(time.Hour), nil, [sha256.Size]byte{}, now.Add(time.Hour))
		return p, who
	}
	change := accounts.PhoneChange{Phone: "+8613800138000"}
	later := now.Add(11 * time.Minute)

	p, who := passwordless(t)
	if _, err := p.service().ChangePhone(t.Context(), who, change); err != nil {
		t.Fatalf("just signed in: %v", err)
	}
	for name, do := range map[string]func() error{
		"phone": func() error {
			_, err := p.serviceAt(later).ChangePhone(t.Context(), who, change)
			return err
		},
		"password": func() error {
			return p.serviceAt(later).ChangePassword(t.Context(), who, accounts.PasswordChange{New: "a long new password"})
		},
		"deletion": func() error { return p.serviceAt(later).Delete(t.Context(), who, "") },
	} {
		if err := do(); !errors.Is(err, session.ErrReauthenticate) {
			t.Errorf("%s long after signing in: %v", name, err)
		}
	}

	if err := p.service().ChangePassword(t.Context(), who, accounts.PasswordChange{New: "a long new password"}); err != nil {
		t.Fatal(err)
	}
	if !p.users[who.UserID].HasPassword() {
		t.Fatal("no password was set")
	}
	if err := p.service().Delete(t.Context(), who, ""); err == nil {
		t.Fatal("deleted without the password that was just set")
	}

	p, who = passwordless(t)
	if err := p.service().Delete(t.Context(), who, ""); err != nil {
		t.Fatal(err)
	}

	p, who = passwordless(t)
	p.fail["sessions.get"] = errors.New("down")
	if err := p.service().Delete(t.Context(), who, ""); !errors.Is(err, p.fail["sessions.get"]) {
		t.Errorf("a failed lookup: %v", err)
	}
	delete(p.fail, "sessions.get")
	delete(p.open, who.SessionID)
	if err := p.service().Delete(t.Context(), who, ""); !errors.Is(err, session.ErrInvalidAccessToken) {
		t.Errorf("an ended session: %v", err)
	}
	if p.users[who.UserID] == nil {
		t.Fatal("the account is gone")
	}
}

// The number an account leaves is texted, and its address mailed.
func TestChangePhoneTellsTheAccount(t *testing.T) {
	p := newPhones(t)
	_, who := p.signedIn()
	for _, number := range []string{"+8613800138000", "+8613900139000"} {
		id, code := p.ask(t, who, number)
		p.texts, p.mail = nil, nil
		if _, err := p.service().ConfirmPhoneChange(t.Context(), who, id, code); err != nil {
			t.Fatal(err)
		}
		if len(p.mail) != 1 || p.mail[0].Template != accounts.PhoneChangedMail || p.mail[0].To != "ada@example.test" {
			t.Fatalf("%s: mailed %v", number, p.mail)
		}
		if number == "+8613900139000" &&
			(len(p.texts) != 1 || p.texts[0].To.String() != "+8613800138000" || p.texts[0].Purpose != codes.PhoneChanged || p.texts[0].Code != "") {
			t.Fatalf("texted %+v", p.texts)
		}
	}
}

// Whoever made an account with an address they do not own cannot give it a way
// in that would outlast the owner taking it.
func TestAnUnprovenAddressGainsNoPhone(t *testing.T) {
	p := newPhones(t)
	_, who := p.signedIn()
	change := accounts.PhoneChange{Phone: "+8613800138000", Password: "old password"}
	id, code := p.ask(t, who, change.Phone)

	squatted := p.users[who.UserID]
	p.users[who.UserID] = user.Restore(squatted.ID(), squatted.PoolID(),
		[]user.Claim{{Identifier: squatted.Email().Identifier()}}, "", squatted.PasswordHash(), user.Active, now)
	if _, err := p.service().ChangePhone(t.Context(), who, change); !errors.Is(err, user.ErrEmailUnverified) {
		t.Errorf("asking: %v", err)
	}
	if _, err := p.service().ConfirmPhoneChange(t.Context(), who, id, code); !errors.Is(err, user.ErrEmailUnverified) {
		t.Errorf("confirming: %v", err)
	}
	if p.users[who.UserID].Phone() != "" {
		t.Fatal("the account has a number")
	}

	// Nor does an app that signs in by password alone text.
	if err := p.app.SetSignIn([]app.Method{app.Password}); err != nil {
		t.Fatal(err)
	}
	if _, err := p.service().ChangePhone(t.Context(), who, change); !errors.Is(err, app.ErrMethodDisabled) {
		t.Errorf("an app without codes: %v", err)
	}
}
