package sessions_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"uuid"

	"github.com/luminyra/seal"
	"github.com/luminyra/veto"
	"github.com/luminyra/ward/internal/application/admission"
	"github.com/luminyra/ward/internal/application/codes"
	"github.com/luminyra/ward/internal/application/sessions"
	"github.com/luminyra/ward/internal/domain/activity"
	"github.com/luminyra/ward/internal/domain/app"
	"github.com/luminyra/ward/internal/domain/challenge"
	"github.com/luminyra/ward/internal/domain/identity"
	"github.com/luminyra/ward/internal/domain/session"
	"github.com/luminyra/ward/internal/domain/user"
	"github.com/luminyra/ward/pkg/clock"
)

// signInApps knows the app, which signs in and up as it says.
type signInApps struct {
	admission string
	methods   []app.Method
	signUp    []user.Kind
	usernames user.UsernamePolicy
}

func (a signInApps) Get(_ context.Context, id uuid.UUID) (*app.App, error) {
	if id != appID {
		return nil, app.ErrNotFound
	}
	found := app.Restore(id, "Shop", nil, app.EmailLinks{}, now)
	if err := found.SetSignIn(a.methods); err != nil {
		return nil, err
	}
	if a.admission != "" {
		if err := found.SetAdmission(a.admission); err != nil {
			return nil, err
		}
	}
	if err := found.SetUsernamePolicy(a.usernames); err != nil {
		return nil, err
	}
	return found, found.SetSignUp(a.signUp)
}

// challenges keeps them as the repository does.
type challenges map[uuid.UUID]*challenge.Challenge

func (r challenges) Add(_ context.Context, c *challenge.Challenge) error {
	r[c.ID()] = c
	return nil
}

func (r challenges) Find(_ context.Context, appID, id uuid.UUID) (*challenge.Challenge, error) {
	c, ok := r[id]
	if !ok || c.AppID() != appID {
		return nil, challenge.ErrInvalidCode
	}
	return c, nil
}

func (r challenges) Use(_ context.Context, appID, id uuid.UUID, fn func(*challenge.Challenge) error) (*challenge.Challenge, error) {
	c, ok := r[id]
	if !ok || c.AppID() != appID {
		return nil, challenge.ErrInvalidCode
	}
	if err := fn(c); err != nil {
		return nil, err
	}
	delete(r, id)
	return c, nil
}

// outbox keeps the codes sent.
type outbox struct {
	sent []codes.Message
	err  error
}

func (o *outbox) SendCode(_ context.Context, m codes.Message) error {
	if o.err != nil {
		return o.err
	}
	o.sent = append(o.sent, m)
	return nil
}

// links records whose link tokens were voided.
type links []uuid.UUID

func (l *links) DeleteAllOfUser(_ context.Context, userID uuid.UUID) error {
	*l = append(*l, userID)
	return nil
}

func (l *links) Replace(_ context.Context, t *user.LinkToken) error {
	*l = append(*l, t.UserID())
	return nil
}

type codeFixture struct {
	*fixture
	apps       *signInApps
	challenges challenges
	mail, text outbox
	links      links
	codes      *codes.Service
	clock      *manual
}

func setupCodes() *codeFixture {
	f := &codeFixture{
		fixture:    setup(now),
		apps:       &signInApps{methods: []app.Method{app.Code}, signUp: []user.Kind{user.EmailKind, user.PhoneKind}},
		challenges: challenges{},
		clock:      &manual{now: now},
	}
	f.codes = &codes.Service{
		Challenges: f.challenges, Mail: &f.mail, Text: &f.text, Sends: open{}, Texts: &budget{}, Guesses: open{}, Tx: f.users, Clock: f.clock,
	}
	f.service = f.serviceWith(policy, clock.Fixed(now))
	f.service.Apps, f.service.Codes, f.service.Links = f.apps, f.codes, &f.links
	return f
}

// send asks for a code and returns how to sign in with the one that went out.
func (f *codeFixture) send(t *testing.T, identifier string) sessions.CodeCredentials {
	t.Helper()
	mails, texts := len(f.mail.sent), len(f.text.sent)
	sent, err := f.service.SendCode(t.Context(), appID, identifier)
	if err != nil {
		t.Fatal(err)
	}
	c := sessions.CodeCredentials{AppID: appID, ChallengeID: sent.ChallengeID.String(), Code: "no code"}
	if !sent.ExpiresAt.Equal(now.Add(challenge.Lifetime)) {
		t.Fatalf("expires at %v", sent.ExpiresAt)
	}
	if out := slices.Concat(f.mail.sent[mails:], f.text.sent[texts:]); len(out) == 1 {
		c.Code = out[0].Code
	}
	return c
}

func TestCodeSignInMakesAndSignsInAccounts(t *testing.T) {
	for identifier, recorded := range map[string][]activity.Kind{
		"Ada@Example.test": {activity.Registered, activity.SignedIn},
		"+8613800138000":   {activity.Registered, activity.SignedIn},
	} {
		f := setupCodes()
		tokens, err := f.service.SignInWithCode(t.Context(), f.send(t, identifier))
		if err != nil {
			t.Fatalf("%s: %v", identifier, err)
		}
		s := f.sessions.byToken[seal.HashOpaqueToken(tokens.RefreshToken)]
		u := f.users[s.UserID()]
		claim := u.Claims()[0]
		if len(f.users) != 1 || claim.VerifiedAt == nil || u.HasPassword() || claim.String() == "" {
			t.Fatalf("%s: made %+v", identifier, u.Claims())
		}
		if got := f.history.kinds(); !slices.Equal(got, recorded) {
			t.Errorf("%s: recorded %v", identifier, got)
		}
		// The next code signs in the same account.
		again, err := f.service.SignInWithCode(t.Context(), f.send(t, identifier))
		if err != nil || f.sessions.byToken[seal.HashOpaqueToken(again.RefreshToken)].UserID() != u.ID() || len(f.users) != 1 {
			t.Fatalf("%s again: %v", identifier, err)
		}
		if got := f.history.kinds(); !slices.Equal(got, []activity.Kind{activity.SignedIn}) {
			t.Errorf("%s again: recorded %v", identifier, got)
		}
	}
}

// A pool that gives usernames gives one to an account made with a code.
func TestCodeSignUpGivesAUsername(t *testing.T) {
	f := setupCodes()
	f.apps.usernames = user.UsernamePolicy{GivenPrefix: "shop_"}
	if _, err := f.service.SignInWithCode(t.Context(), f.send(t, "+8613800138000")); err != nil {
		t.Fatal(err)
	}
	for _, u := range f.users {
		if !strings.HasPrefix(u.Username(), "shop_") || u.UsernameChosenAt() != nil || u.Phone() != "+8613800138000" {
			t.Errorf("made %+v", u.Claims())
		}
	}
}

// Whoever proves an address takes the account that another may have made
// with it: their password, sessions and links go.
func TestCodeSignInTakesOverAnUnprovenAccount(t *testing.T) {
	f := setupCodes()
	f.apps.methods = []app.Method{app.Password, app.Code}
	squatted := f.users.add("ada@example.test", "hashed:pw", user.Active)
	theirs, err := f.service.Login(t.Context(), sessions.Credentials{AppID: appID, Identifier: "ada@example.test", Password: "pw"})
	if err != nil {
		t.Fatal(err)
	}
	f.history.kinds()

	mine, err := f.service.SignInWithCode(t.Context(), f.send(t, "ADA@example.test"))
	if err != nil {
		t.Fatal(err)
	}
	// The code went to the account's own spelling.
	if to := f.mail.sent[0].To.String(); to != "ada@example.test" {
		t.Errorf("sent to %s", to)
	}
	if squatted.HasPassword() || squatted.Claims()[0].VerifiedAt == nil || !slices.Equal(f.links, links{squatted.ID()}) {
		t.Fatalf("left with %+v, links voided for %v", squatted.Claims(), f.links)
	}
	old := f.sessions.byToken[seal.HashOpaqueToken(theirs.RefreshToken)]
	if old.EndReason() != session.PasswordRemoved || old.EndedAt() == nil || f.sessions.byToken[seal.HashOpaqueToken(mine.RefreshToken)].EndedAt() != nil {
		t.Fatal("the wrong sessions ended")
	}
	want := []activity.Kind{activity.EmailVerified, activity.PasswordRemoved, activity.SignedIn}
	if got := f.history.kinds(); !slices.Equal(got, want) {
		t.Errorf("recorded %v, want %v", got, want)
	}
}

func TestCodeSignInKeepsTheProvenAccount(t *testing.T) {
	f := setupCodes()
	ada := f.users.add("ada@example.test", "hashed:pw", user.Active)
	ada.VerifyEmail(now)
	if _, err := f.service.SignInWithCode(t.Context(), f.send(t, "ada@example.test")); err != nil {
		t.Fatal(err)
	}
	if !ada.HasPassword() || len(f.links) != 0 {
		t.Fatal("a proven account lost its password")
	}
}

// The answer to SendCode does not tell whether there is an account.
func TestSendCodeWithholds(t *testing.T) {
	f := setupCodes()
	f.apps.methods = []app.Method{app.Password, app.Code}
	f.apps.signUp = []user.Kind{user.UsernameKind}
	for _, identifier := range []string{"nobody@example.test", "+8613800138000"} {
		c := f.send(t, identifier)
		if len(f.mail.sent)+len(f.text.sent) != 0 {
			t.Fatalf("%s was sent a code", identifier)
		}
		if _, err := f.service.SignInWithCode(t.Context(), c); !errors.Is(err, challenge.ErrInvalidCode) {
			t.Errorf("%s: got %v", identifier, err)
		}
	}
}

func TestCodeSignInRefusals(t *testing.T) {
	f := setupCodes()
	c := f.send(t, "ada@example.test")

	wrong := c
	wrong.Code = "x"
	for range challenge.MaxAttempts {
		if _, err := f.service.SignInWithCode(t.Context(), wrong); !errors.Is(err, challenge.ErrInvalidCode) {
			t.Fatalf("got %v", err)
		}
	}
	if _, err := f.service.SignInWithCode(t.Context(), c); !errors.Is(err, challenge.ErrInvalidCode) {
		t.Fatalf("a code worked after %d wrong tries: %v", challenge.MaxAttempts, err)
	}

	second := f.send(t, "ada@example.test")
	f.clock.now = now.Add(challenge.Lifetime)
	if _, err := f.service.SignInWithCode(t.Context(), second); !errors.Is(err, challenge.ErrInvalidCode) {
		t.Fatalf("an expired code: %v", err)
	}
	f.clock.now = now

	for name, id := range map[string]string{"nonsense": "nonsense", "unknown": uuid.NewV7().String()} {
		if _, err := f.service.SignInWithCode(t.Context(), sessions.CodeCredentials{AppID: appID, ChallengeID: id, Code: "1"}); !errors.Is(err, challenge.ErrInvalidCode) {
			t.Errorf("%s: %v", name, err)
		}
	}
	// A code for another purpose does not sign in.
	phone, err := user.ParsePhone("+8613800138000")
	if err != nil {
		t.Fatal(err)
	}
	a, err := f.apps.Get(t.Context(), appID)
	if err != nil {
		t.Fatal(err)
	}
	sent, err := f.codes.Send(t.Context(), codes.Request{App: a, Purpose: challenge.ChangePhone, To: phone, UserID: uuid.NewV7()})
	if err != nil {
		t.Fatal(err)
	}
	other := sessions.CodeCredentials{AppID: appID, ChallengeID: sent.ChallengeID.String(), Code: f.text.sent[0].Code}
	if _, err := f.service.SignInWithCode(t.Context(), other); !errors.Is(err, challenge.ErrInvalidCode) {
		t.Fatalf("a code to change the number signed in: %v", err)
	}
	if len(f.users) != 0 {
		t.Fatalf("accounts were made: %v", f.users)
	}

	_, err = f.service.SignInWithCode(t.Context(), sessions.CodeCredentials{AppID: appID})
	if invalid, ok := errors.AsType[*veto.Error](err); !ok || len(invalid.Violations) != 2 {
		t.Errorf("nothing to check: %v", err)
	}
}

// The account may go, or be disabled, between sending a code and its entry.
func TestCodeSignInOfAChangedAccount(t *testing.T) {
	f := setupCodes()
	ada := f.users.add("ada@example.test", "hashed:pw", user.Active)
	c := f.send(t, "ada@example.test")
	ada.Disable(user.Disabling{})
	disabled := func(what string, c sessions.CodeCredentials) {
		t.Helper()
		_, err := f.service.SignInWithCode(t.Context(), c)
		if _, ok := errors.AsType[*session.DisabledError](err); !ok {
			t.Fatalf("%s: %v", what, err)
		}
	}
	disabled("disabled since", c)
	disabled("disabled before", f.send(t, "ada@example.test"))
	f.apps.methods, f.apps.signUp = []app.Method{app.Password, app.Code}, []user.Kind{user.UsernameKind}
	ada.Enable()
	c = f.send(t, "ada@example.test")
	delete(f.users, ada.ID())
	if _, err := f.service.SignInWithCode(t.Context(), c); !errors.Is(err, challenge.ErrInvalidCode) {
		t.Fatalf("a deleted account: %v", err)
	}
}

func TestSendCodeRefusals(t *testing.T) {
	f := setupCodes()
	for _, identifier := range []string{"ada", "", "not an address@"} {
		_, err := f.service.SendCode(t.Context(), appID, identifier)
		if _, ok := errors.AsType[*veto.Error](err); !ok {
			t.Errorf("%q: %v", identifier, err)
		}
	}
	if _, err := f.service.SendCode(t.Context(), otherID, "ada@example.test"); !errors.Is(err, app.ErrNotFound) {
		t.Errorf("an unknown app: %v", err)
	}
	if _, err := f.service.SendCode(t.Context(), appID, "broken@example.test"); err == nil {
		t.Error("a failed lookup was hidden")
	}
	f.mail.err = errors.New("queue down")
	if _, err := f.service.SendCode(t.Context(), appID, "ada@example.test"); !errors.Is(err, f.mail.err) {
		t.Errorf("a failed send: %v", err)
	}
	f.codes.Text = nil
	if _, err := f.service.SendCode(t.Context(), appID, "+8613800138000"); !errors.Is(err, codes.ErrNoTexts) {
		t.Errorf("no way to text: %v", err)
	}
	f.codes.Sends = shut{}
	if _, err := f.service.SendCode(t.Context(), appID, "ada@example.test"); !errors.Is(err, errShut) {
		t.Errorf("a throttled send: %v", err)
	}

	// Each method works only where the app has it.
	if _, err := f.service.Login(t.Context(), sessions.Credentials{AppID: appID, Identifier: "ada@example.test", Password: "pw"}); !errors.Is(err, app.ErrMethodDisabled) {
		t.Errorf("a password where codes alone sign in: %v", err)
	}
	f.apps.methods, f.apps.signUp = []app.Method{app.Password}, []user.Kind{user.EmailKind}
	if _, err := f.service.SendCode(t.Context(), appID, "ada@example.test"); !errors.Is(err, app.ErrMethodDisabled) {
		t.Errorf("a code where passwords alone sign in: %v", err)
	}
	if _, err := f.service.SignInWithCode(t.Context(), sessions.CodeCredentials{AppID: appID, ChallengeID: "c", Code: "1"}); !errors.Is(err, app.ErrMethodDisabled) {
		t.Errorf("signing in by code where passwords alone do: %v", err)
	}
}

var errShut = errors.New("over the limit")

// shut lets no call through.
type shut struct{}

func (shut) Allow(context.Context, *app.App, user.Identifier) error { return errShut }

// taken stands for another sign-up that wins the race for an identifier.
type taken struct {
	users
	winner func()
}

func (r taken) Add(context.Context, *user.User) error {
	r.winner()
	return user.ErrEmailTaken
}

func TestCodeSignInRacingASignUp(t *testing.T) {
	f := setupCodes()
	c := f.send(t, "ada@example.test")
	var winner *user.User
	f.service.Users = taken{users: f.users, winner: func() { winner = f.users.add("ada@example.test", "", user.Active) }}
	tokens, err := f.service.SignInWithCode(t.Context(), c)
	if err != nil {
		t.Fatal(err)
	}
	if got := f.sessions.byToken[seal.HashOpaqueToken(tokens.RefreshToken)].UserID(); got != winner.ID() {
		t.Fatalf("signed in %v, want the account that was made", got)
	}
}

// budget records who each text was counted against, and refuses with err.
type budget struct {
	asked []uuid.UUID
	err   error
}

func (b *budget) Allow(_ context.Context, _ *app.App, userID uuid.UUID) error {
	b.asked = append(b.asked, userID)
	return b.err
}

// guesses records what codes were entered for, and refuses with err.
type guesses struct {
	entered []string
	err     error
}

func (g *guesses) Allow(_ context.Context, _ *app.App, id user.Identifier) error {
	g.entered = append(g.entered, id.String())
	return g.err
}

// Every entry counts against what the code was sent to, and a wrong one is
// recorded on the account.
func TestCodeEntriesAreCounted(t *testing.T) {
	f := setupCodes()
	ada := f.users.add("ada@example.test", "", user.Active)
	counted := &guesses{}
	f.codes.Guesses = counted
	first, second := f.send(t, "ada@example.test"), f.send(t, "ada@example.test")

	wrong := first
	wrong.Code = "x"
	if _, err := f.service.SignInWithCode(t.Context(), wrong); !errors.Is(err, challenge.ErrInvalidCode) {
		t.Fatalf("got %v", err)
	}
	if got := f.history.kinds(); !slices.Equal(got, []activity.Kind{activity.SignInFailed}) || f.history.err != nil {
		t.Fatalf("recorded %v", got)
	}
	f.history.err = errors.New("database down")
	if _, err := f.service.SignInWithCode(t.Context(), wrong); !errors.Is(err, f.history.err) {
		t.Fatalf("an unrecorded failure: %v", err)
	}
	f.history.err = nil

	counted.err = errShut
	if _, err := f.service.SignInWithCode(t.Context(), first); !errors.Is(err, errShut) {
		t.Fatalf("over the limit: %v", err)
	}
	counted.err = nil
	// Asking for another code leaves the first working.
	for _, c := range []sessions.CodeCredentials{first, second} {
		if _, err := f.service.SignInWithCode(t.Context(), c); err != nil {
			t.Fatal(err)
		}
	}
	if len(counted.entered) != 5 || counted.entered[0] != ada.Handle().String() {
		t.Fatalf("counted %v", counted.entered)
	}
}

// Texts count against whoever causes them, whether or not one goes out.
func TestSendCodeCountsTexts(t *testing.T) {
	f := setupCodes()
	spent := &budget{}
	f.codes.Texts = spent
	f.apps.methods, f.apps.signUp = []app.Method{app.Password, app.Code}, []user.Kind{user.UsernameKind}
	f.send(t, "+8613800138000")
	f.send(t, "ada@example.test")
	if len(spent.asked) != 1 || spent.asked[0] != (uuid.UUID{}) || len(f.text.sent) != 0 {
		t.Fatalf("counted %v", spent.asked)
	}
	spent.err = errShut
	if _, err := f.service.SendCode(t.Context(), appID, "+8613800138000"); !errors.Is(err, errShut) {
		t.Fatalf("over the limit: %v", err)
	}
}

// An unproven identifier of an account that has a proven one, such as a number
// copied wrong from another system, does not sign in to it.
func TestAnUnprovenIdentifierBesideAProvenOne(t *testing.T) {
	f := setupCodes()
	verified := now
	number, err := user.ParsePhone("+8613800138000")
	if err != nil {
		t.Fatal(err)
	}
	ada := user.Restore(uuid.NewV7(), appID, []user.Claim{
		{Identifier: user.RestoreEmail("ada@example.test").Identifier(), VerifiedAt: &verified}, {Identifier: number},
	}, "", "hashed:pw", user.Active, now)
	f.users[ada.ID()] = ada

	c := f.send(t, number.String())
	if len(f.text.sent) != 0 {
		t.Fatal("the number was sent a code")
	}
	if _, err := f.service.SignInWithCode(t.Context(), c); !errors.Is(err, challenge.ErrInvalidCode) || !ada.HasPassword() {
		t.Fatalf("got %v", err)
	}
	// Nor does a code sent before the address was proven.
	ada = user.Restore(ada.ID(), appID, []user.Claim{{Identifier: user.RestoreEmail("ada@example.test").Identifier()}, {Identifier: number}},
		"", "hashed:pw", user.Active, now)
	f.users[ada.ID()] = ada
	c = f.send(t, number.String())
	ada.VerifyEmail(now)
	if _, err := f.service.SignInWithCode(t.Context(), c); !errors.Is(err, challenge.ErrInvalidCode) || !ada.HasPassword() || ada.PhoneVerified() {
		t.Fatalf("got %v", err)
	}
}

func TestAdmissionOnlyForNewAccounts(t *testing.T) {
	for _, method := range []string{"code", "provider"} {
		t.Run(method, func(t *testing.T) {
			f := setupCodes()
			signIn := func() error {
				const email = "ada@example.test"
				if method == "code" {
					_, err := f.service.SignInWithCode(t.Context(), f.send(t, email))
					return err
				}
				_, err := f.service.SignInWithIdentity(t.Context(), sessions.IdentityCredentials{AppID: appID, Identity: identity.External{
					Provider: "google", Issuer: "https://accounts.google.com", Subject: "ada", Email: email, EmailVerified: true,
				}})
				return err
			}
			f.apps.admission = app.InviteOnly
			if err := signIn(); !errors.Is(err, admission.ErrRequired) || len(f.users) != 0 {
				t.Fatalf("missing invitation: %v, %d users", err, len(f.users))
			}
			for _, policy := range []string{app.Open, app.InviteOnly, app.Closed} {
				f.apps.admission = policy
				if err := signIn(); err != nil || len(f.users) != 1 {
					t.Fatalf("%s: %v, %d users", policy, err, len(f.users))
				}
			}
		})
	}
}
