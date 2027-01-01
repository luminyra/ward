package rpc

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"
	"uuid"

	appv1 "github.com/luminyra/ward/api/gen/go/ward/app/v1"
	userv1 "github.com/luminyra/ward/api/gen/go/ward/user/v1"
	"github.com/luminyra/ward/internal/application/accounts"
	"github.com/luminyra/ward/internal/application/apps"
	"github.com/luminyra/ward/internal/domain/app"
	"github.com/luminyra/ward/internal/domain/challenge"
	"github.com/luminyra/ward/internal/domain/session"
	"github.com/luminyra/ward/internal/domain/user"
	"google.golang.org/protobuf/types/known/durationpb"
)

// testDefaults are those of a deployment without an API to check passwords.
var testDefaults = app.Defaults{
	Sessions: session.Times{Idle: 720 * time.Hour, Lifetime: 2160 * time.Hour},
	Accounts: app.AccountRates{
		Login: app.RatePair{PerSource: app.Rate{Max: 10, Window: time.Hour}, PerAccount: app.Rate{Max: 50, Window: time.Hour}},
		Mail:  app.RatePair{PerSource: app.Rate{Max: 3, Window: 36 * time.Minute}, PerAccount: app.Rate{Max: 6, Window: 36 * time.Minute}},
	},
	Texts: app.Rate{Max: 300, Window: 30 * time.Minute},
}

// changed records the call and answers with an app that change was made to.
func (r appsSpy) changed(method string, id uuid.UUID, change func(*app.App) error) (*app.App, error) {
	a := app.Restore(shop.ID(), shop.Name(), nil, app.EmailLinks{}, shop.CreatedAt())
	if err := change(a); err != nil {
		return nil, err
	}
	return a, r.record(method, id)
}

func (r appsSpy) SetPasswordPolicy(_ context.Context, id uuid.UUID, p apps.PasswordRules) (*app.App, error) {
	return r.changed("SetPasswordPolicy", id, func(a *app.App) error {
		return a.SetPasswordPolicy(user.PasswordPolicy{MinLength: p.MinLength, AllowBreached: p.BreachCheck != nil && !*p.BreachCheck})
	})
}

func (r appsSpy) SetAccountRates(_ context.Context, id uuid.UUID, rates app.AccountRates) (*app.App, error) {
	return r.changed("SetAccountRates", id, func(a *app.App) error { return a.SetAccountRates(rates) })
}

func (r appsSpy) SetSessionTimes(_ context.Context, id uuid.UUID, times session.Times) (*app.App, error) {
	return r.changed("SetSessionTimes", id, func(a *app.App) error { return a.SetSessionTimes(times) })
}

func (r appsSpy) SetCodePolicy(_ context.Context, id uuid.UUID, p challenge.Policy) (*app.App, error) {
	return r.changed("SetCodePolicy", id, func(a *app.App) error { return a.SetCodePolicy(p) })
}

func (r appsSpy) SetDeviceLoginLifetime(_ context.Context, id uuid.UUID, d time.Duration) (*app.App, error) {
	return r.changed("SetDeviceLoginLifetime", id, func(a *app.App) error { return a.SetDeviceLoginLifetime(d) })
}

func (r appsSpy) SetTextRate(_ context.Context, id uuid.UUID, rate app.Rate) (*app.App, error) {
	return r.changed("SetTextRate", id, func(a *app.App) error { return a.SetTextRate(rate) })
}

func TestAppServerSetsPolicies(t *testing.T) {
	used := &spy{}
	defaults := testDefaults
	defaults.Breaches = true
	s := NewAppServer(appsSpy{spy: used}, noIcon, defaults)
	id, ctx, off := shop.ID().String(), t.Context(), false
	rate := func(n int32) *appv1.Rate { return &appv1.Rate{Max: n, Window: durationpb.New(time.Hour)} }
	for method, call := range map[string]func(string) (*appv1.App, error){
		"SetPasswordPolicy": func(id string) (*appv1.App, error) {
			return s.SetPasswordPolicy(ctx, &appv1.SetPasswordPolicyRequest{AppId: id, MinLength: 14, BreachCheck: &off})
		},
		"SetAccountRates": func(id string) (*appv1.App, error) {
			return s.SetAccountRates(ctx, &appv1.SetAccountRatesRequest{AppId: id, LoginPerSource: rate(5), LoginPerAccount: rate(20)})
		},
		"SetSessionTimes": func(id string) (*appv1.App, error) {
			return s.SetSessionPolicy(ctx, &appv1.SetSessionPolicyRequest{AppId: id, Idle: durationpb.New(time.Hour), Lifetime: durationpb.New(24 * time.Hour)})
		},
		"SetCodePolicy": func(id string) (*appv1.App, error) {
			return s.SetCodePolicy(ctx, &appv1.SetCodePolicyRequest{AppId: id, Lifetime: durationpb.New(5 * time.Minute), MaxAttempts: 3})
		},
		"SetDeviceLoginLifetime": func(id string) (*appv1.App, error) {
			return s.SetDeviceLoginLifetime(ctx, &appv1.SetDeviceLoginLifetimeRequest{AppId: id, Lifetime: durationpb.New(5 * time.Minute)})
		},
		"SetTextRate": func(id string) (*appv1.App, error) {
			return s.SetTextRate(ctx, &appv1.SetTextRateRequest{AppId: id, PerApp: rate(100)})
		},
	} {
		used.err = nil
		set, err := call(id)
		expect(t, used, method, err)
		// Each call changes its own, and the rest show the deployment's.
		wantLength, wantIdle := int32(10), 720*time.Hour
		if method == "SetPasswordPolicy" {
			wantLength = 14
		}
		if method == "SetSessionTimes" {
			wantIdle = time.Hour
		}
		if p := set.GetPasswordPolicy(); p.GetMinLength() != wantLength || p.GetBreachCheck() == (method == "SetPasswordPolicy") || !p.GetBreachCheckAvailable() {
			t.Errorf("%s: passwords %v", method, p)
		}
		if p := set.GetSessionPolicy(); p.GetIdle().AsDuration() != wantIdle || p.GetCustomized() != (method == "SetSessionTimes") {
			t.Errorf("%s: sessions %v", method, p)
		}
		if r := set.GetAccountRates(); r.GetLoginCustomized() != (method == "SetAccountRates") || r.GetMailCustomized() ||
			r.GetLoginPerSource().GetMax() == 5 != r.GetLoginCustomized() || r.GetMailPerSource().GetWindow().AsDuration() != 36*time.Minute {
			t.Errorf("%s: rates %v", method, r)
		}
		if r := set.GetTextRate(); r.GetCustomized() != (method == "SetTextRate") || r.GetPerApp().GetMax() == 100 != r.GetCustomized() {
			t.Errorf("%s: texts %v", method, r)
		}
		if (set.GetCodePolicy().GetMaxAttempts() == 3) != (method == "SetCodePolicy") ||
			(set.GetDeviceLoginLifetime().AsDuration() == 5*time.Minute) != (method == "SetDeviceLoginLifetime") {
			t.Errorf("%s: codes %v, device logins %v", method, set.GetCodePolicy(), set.GetDeviceLoginLifetime())
		}
		if _, err := call("nope"); !errors.Is(err, app.ErrNotFound) {
			t.Errorf("%s of a malformed app: %v", method, err)
		}
		used.err = errors.New("database down")
		if _, err := call(id); !errors.Is(err, used.err) {
			t.Errorf("%s: got %v", method, err)
		}
	}
}

func (s *spy) Rules(_ context.Context, appID uuid.UUID) (accounts.Rules, error) {
	return accounts.Rules{
		Passwords: user.PasswordPolicy{MinLength: 14}, SignIn: []app.Method{app.Password}, SignUp: []user.Kind{user.EmailKind}, Admission: app.InviteOnly,
	}, s.record("Rules", appID)
}

// Anyone who names the app may read the rules, signed in or not.
func TestGetAccountRules(t *testing.T) {
	used := &spy{}
	s := NewUserServer(used, nil, nil, nil)
	got, err := serve(t, shopBrowser(), userv1.UserService_GetAccountRules_FullMethodName, s.GetAccountRules, &userv1.GetAccountRulesRequest{})
	expect(t, used, "Rules", err)
	if got.GetMinPasswordLength() != 14 || got.GetMaxPasswordLength() != 128 || got.GetAdmission() != "invite_only" ||
		!slices.Equal(got.GetSignIn(), []string{"password"}) || !slices.Equal(got.GetSignUp(), []string{"email"}) {
		t.Fatalf("got %v", got)
	}
	if _, err := s.GetAccountRules(t.Context(), &userv1.GetAccountRulesRequest{}); !errors.Is(err, errUnknownApp) {
		t.Fatalf("without an app: %v", err)
	}
}
