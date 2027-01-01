package sessions_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"
	"uuid"

	"github.com/luminyra/veto"
	"github.com/luminyra/ward/internal/application/sessions"
	"github.com/luminyra/ward/internal/domain/activity"
	"github.com/luminyra/ward/internal/domain/factor"
	"github.com/luminyra/ward/internal/domain/factor/factortest"
	"github.com/luminyra/ward/internal/domain/session"
	"github.com/luminyra/ward/internal/domain/user"
	"github.com/luminyra/ward/pkg/clock"
)

var adaSignsIn = sessions.Credentials{AppID: appID, Identifier: "ada@example.test", Password: "pw"}

var errClosed = errors.New("over the limit")

// closed lets no call through.
type closed struct{}

func (closed) Allow(context.Context, uuid.UUID, factor.Digest) error { return errClosed }

// budgets records under what the entries of second factors counted.
type budgets []factor.Digest

func (b *budgets) Allow(_ context.Context, _ uuid.UUID, password factor.Digest) error {
	*b = append(*b, password)
	return nil
}

// rollingBack is a transaction that takes back what it did to the factors
// when it fails.
type rollingBack struct {
	factors *factortest.Memory
}

func (r rollingBack) Tx(ctx context.Context, fn func(context.Context) error) error {
	restore := r.factors.Snapshot()
	err := fn(ctx)
	if err != nil {
		restore()
	}
	return err
}

// enrolled is a fixture whose user has a second factor.
type enrolled struct {
	*fixture
	ada      *user.User
	secret   []byte
	recovery []string
}

func setupFactor() *enrolled {
	f := &enrolled{fixture: setup(now)}
	f.ada = f.users.add("ada@example.test", "hashed:pw", user.Active)
	f.secret, f.recovery = f.factors.Enroll(f.ada.ID(), now)
	f.service.Tx = rollingBack{f.factors}
	return f
}

// wait signs in with the password and returns how to finish with code.
func (f *enrolled) wait(t *testing.T, code string) sessions.FactorCredentials {
	t.Helper()
	tokens, err := f.service.Login(t.Context(), adaSignsIn)
	if err != nil || tokens.SecondFactor == nil {
		t.Fatalf("got %+v, %v", tokens, err)
	}
	return sessions.FactorCredentials{AppID: appID, ChallengeID: tokens.SecondFactor.ChallengeID.String(), Code: code}
}

func (f *enrolled) code() string { return factortest.Code(f.secret, now) }

// wrong is a code that the authenticator shows at no accepted time.
func (f *enrolled) wrong() string {
	for n := range 10 {
		code := strings.Repeat(string(rune('0'+n)), 6)
		if !slices.ContainsFunc([]time.Duration{-30 * time.Second, 0, 30 * time.Second}, func(d time.Duration) bool {
			return factortest.Code(f.secret, now.Add(d)) == code
		}) {
			return code
		}
	}
	panic("unreachable")
}

func TestLoginAsksForTheSecondFactor(t *testing.T) {
	f := setupFactor()
	tokens, err := f.service.Login(t.Context(), adaSignsIn)
	if err != nil {
		t.Fatal(err)
	}
	s := tokens.SecondFactor
	if tokens.AccessToken != "" || tokens.RefreshToken != "" || len(f.sessions.all()) != 0 ||
		!slices.Equal(s.Methods, []factor.Method{factor.AuthenticatorMethod, factor.RecoveryMethod}) ||
		!s.ExpiresAt.Equal(now.Add(factor.PendingLifetime)) {
		t.Fatalf("got %+v", tokens)
	}
	if got := f.history.kinds(); len(got) != 0 {
		t.Errorf("recorded %v before the sign-in", got)
	}

	c := sessions.FactorCredentials{AppID: appID, ChallengeID: s.ChallengeID.String(), Code: f.wrong()}
	if _, err := f.service.VerifyFactor(t.Context(), c); !errors.Is(err, factor.ErrInvalidCode) {
		t.Fatalf("a wrong code: %v", err)
	}
	// Authenticators show their digits in groups.
	code := f.code()
	c.Code = code[:3] + " " + code[3:]
	got, err := f.service.VerifyFactor(t.Context(), c)
	if err != nil || got.AccessToken == "" || got.SecondFactor != nil || len(f.sessions.all()) != 1 {
		t.Fatalf("got %+v, %v", got, err)
	}
	want := []activity.Kind{activity.FactorRejected, activity.SignedIn}
	if got := f.history.kinds(); !slices.Equal(got, want) {
		t.Errorf("recorded %v, want %v", got, want)
	}
	if _, err := f.service.VerifyFactor(t.Context(), c); !errors.Is(err, factor.ErrNoPending) {
		t.Fatalf("a finished sign-in: %v", err)
	}
	// Nor does the code work in another sign-in.
	if _, err := f.service.VerifyFactor(t.Context(), f.wait(t, code)); !errors.Is(err, factor.ErrInvalidCode) {
		t.Fatalf("a code used twice: %v", err)
	}
}

func TestVerifyFactorWithARecoveryCode(t *testing.T) {
	f := setupFactor()
	// However it is typed.
	typed := strings.ToUpper(strings.ReplaceAll(f.recovery[3], "-", " "))
	tokens, err := f.service.VerifyFactor(t.Context(), f.wait(t, typed))
	if err != nil || tokens.AccessToken == "" {
		t.Fatalf("got %+v, %v", tokens, err)
	}
	want := []activity.Kind{activity.RecoveryCodeUsed, activity.SignedIn}
	if got := f.history.kinds(); !slices.Equal(got, want) {
		t.Errorf("recorded %v, want %v", got, want)
	}
	if left, _ := f.factors.RecoveryCodesLeft(t.Context(), f.ada.ID()); left != len(f.recovery)-1 {
		t.Errorf("%d codes left", left)
	}
	if _, err := f.service.VerifyFactor(t.Context(), f.wait(t, f.recovery[3])); !errors.Is(err, factor.ErrInvalidCode) {
		t.Fatalf("a used recovery code: %v", err)
	}
}

func TestVerifyFactorRefusals(t *testing.T) {
	for name, tc := range map[string]struct {
		change func(*enrolled, *sessions.Service, *sessions.FactorCredentials)
		want   error
	}{
		"a malformed challenge": {func(_ *enrolled, _ *sessions.Service, c *sessions.FactorCredentials) { c.ChallengeID = "x" }, factor.ErrNoPending},
		"an unknown challenge": {func(_ *enrolled, _ *sessions.Service, c *sessions.FactorCredentials) {
			c.ChallengeID = uuid.NewV7().String()
		}, factor.ErrNoPending},
		"a late code": {func(_ *enrolled, s *sessions.Service, _ *sessions.FactorCredentials) {
			s.Clock = clock.Fixed(now.Add(factor.PendingLifetime))
		}, factor.ErrNoPending},
		"a changed password": {func(f *enrolled, _ *sessions.Service, _ *sessions.FactorCredentials) {
			_ = f.ada.ChangePassword("hashed:another")
		}, factor.ErrNoPending},
		"a disabled account": {func(f *enrolled, _ *sessions.Service, _ *sessions.FactorCredentials) { f.ada.Disable(user.Disabling{}) }, factor.ErrNoPending},
		"a deleted account":  {func(f *enrolled, _ *sessions.Service, _ *sessions.FactorCredentials) { delete(f.users, f.ada.ID()) }, factor.ErrNoPending},
		"a removed authenticator": {func(f *enrolled, _ *sessions.Service, _ *sessions.FactorCredentials) {
			delete(f.factors.TOTPs, f.ada.ID())
		}, factor.ErrNoPending},
		"too many tries of the account": {func(_ *enrolled, s *sessions.Service, _ *sessions.FactorCredentials) { s.Guesses = closed{} }, errClosed},
	} {
		f := setupFactor()
		c := f.wait(t, f.code())
		service := f.serviceWith(policy, clock.Fixed(now))
		tc.change(f, service, &c)
		if _, err := service.VerifyFactor(t.Context(), c); !errors.Is(err, tc.want) {
			t.Errorf("%s: got %v, want %v", name, err, tc.want)
		}
		if len(f.sessions.all()) != 0 {
			t.Errorf("%s: signed in", name)
		}
	}

	f := setupFactor()
	_, err := f.service.VerifyFactor(t.Context(), sessions.FactorCredentials{AppID: appID})
	if invalid, ok := errors.AsType[*veto.Error](err); !ok || len(invalid.Violations) != 2 {
		t.Errorf("nothing entered: %v", err)
	}
}

func TestVerifyFactorTakesFiveCodes(t *testing.T) {
	f := setupFactor()
	c := f.wait(t, f.wrong())
	for range 5 {
		if _, err := f.service.VerifyFactor(t.Context(), c); !errors.Is(err, factor.ErrInvalidCode) {
			t.Fatalf("got %v", err)
		}
	}
	c.Code = f.code()
	if _, err := f.service.VerifyFactor(t.Context(), c); !errors.Is(err, factor.ErrNoPending) {
		t.Fatalf("a sixth code: %v", err)
	}
}

// The login policy speaks once both factors are given.
func TestVerifyFactorFollowsTheLoginPolicy(t *testing.T) {
	f := setupFactor()
	f.policy = session.LoginPolicy{Rules: []session.PlatformRule{{Platform: session.IOS, Conflict: session.Reject}}}
	signIn := adaSignsIn
	signIn.Device = session.Device{ID: "one", Platform: session.IOS}
	finish := func(recovery string) error {
		tokens, err := f.service.Login(t.Context(), signIn)
		if err != nil || tokens.SecondFactor == nil {
			t.Fatalf("got %+v, %v", tokens, err)
		}
		_, err = f.service.VerifyFactor(t.Context(), sessions.FactorCredentials{
			AppID: appID, ChallengeID: tokens.SecondFactor.ChallengeID.String(), Code: recovery,
		})
		return err
	}
	if err := finish(f.recovery[0]); err != nil {
		t.Fatal(err)
	}
	signIn.Device.ID = "another"
	if err := finish(f.recovery[1]); !errors.Is(err, session.ErrSignInRejected) {
		t.Fatalf("got %v", err)
	}
	// What is refused costs no code.
	if left, _ := f.factors.RecoveryCodesLeft(t.Context(), f.ada.ID()); left != len(f.recovery)-1 {
		t.Errorf("%d codes left", left)
	}
}

// A sign-in that is over takes nothing from the account's budget, whatever
// the code, and each password has a budget of its own.
func TestDeadSignInsTakeNoBudget(t *testing.T) {
	f := setupFactor()
	spent := &budgets{}
	f.service.Guesses = spent
	c := f.wait(t, f.wrong())
	for range 8 {
		_, _ = f.service.VerifyFactor(t.Context(), c)
	}
	if len(*spent) != 5 {
		t.Fatalf("counted %d entries", len(*spent))
	}

	old := (*spent)[0]
	c = f.wait(t, f.code())
	_ = f.ada.ChangePassword("hashed:another")
	for _, code := range []string{f.code(), f.wrong()} {
		c.Code = code
		if _, err := f.service.VerifyFactor(t.Context(), c); !errors.Is(err, factor.ErrNoPending) {
			t.Fatalf("after the password changed: %v", err)
		}
	}
	if len(*spent) != 5 {
		t.Fatalf("counted %d entries", len(*spent))
	}
	signIn := adaSignsIn
	signIn.Password = "another"
	tokens, err := f.service.Login(t.Context(), signIn)
	if err != nil {
		t.Fatal(err)
	}
	c.ChallengeID = tokens.SecondFactor.ChallengeID.String()
	_, _ = f.service.VerifyFactor(t.Context(), c)
	if len(*spent) != 6 || (*spent)[5] == old {
		t.Fatal("the new password shares the old one's budget")
	}
}

func TestSigningOutEverywhereEndsWaitingSignIns(t *testing.T) {
	f := setupFactor()
	c := f.wait(t, f.code())
	if err := f.service.RevokeAll(t.Context(), session.Identity{AppID: appID, UserID: f.ada.ID()}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.service.VerifyFactor(t.Context(), c); !errors.Is(err, factor.ErrNoPending) {
		t.Fatalf("got %v", err)
	}
}

func TestCodeSignInAsksForTheSecondFactor(t *testing.T) {
	f := setupCodes()
	ada := f.users.add("ada@example.test", "hashed:pw", user.Active)
	ada.VerifyEmail(now)
	_, recovery := f.factors.Enroll(ada.ID(), now)
	tokens, err := f.service.SignInWithCode(t.Context(), f.send(t, "ada@example.test"))
	if err != nil || tokens.SecondFactor == nil || tokens.AccessToken != "" {
		t.Fatalf("got %+v, %v", tokens, err)
	}
	tokens, err = f.service.VerifyFactor(t.Context(), sessions.FactorCredentials{
		AppID: appID, ChallengeID: tokens.SecondFactor.ChallengeID.String(), Code: recovery[0],
	})
	if err != nil || tokens.AccessToken == "" {
		t.Fatalf("got %+v, %v", tokens, err)
	}
}

// Whoever proves an address takes the account, second factor and all: it was
// set by someone who never proved anything.
func TestCodeSignInRemovesAnUnprovenAccountsFactor(t *testing.T) {
	f := setupCodes()
	squatted := f.users.add("ada@example.test", "hashed:pw", user.Active)
	f.factors.Enroll(squatted.ID(), now)
	tokens, err := f.service.SignInWithCode(t.Context(), f.send(t, "ada@example.test"))
	if err != nil || tokens.SecondFactor != nil || tokens.AccessToken == "" {
		t.Fatalf("got %+v, %v", tokens, err)
	}
	if len(f.factors.TOTPs) != 0 || len(f.factors.Codes) != 0 {
		t.Fatal("the factor stayed")
	}
	if got := f.history.kinds(); !slices.Contains(got, activity.TOTPDisabled) {
		t.Errorf("recorded %v", got)
	}
}
