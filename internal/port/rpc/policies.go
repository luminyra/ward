package rpc

import (
	"context"
	"math"

	appv1 "github.com/luminyra/ward/api/gen/go/ward/app/v1"
	"github.com/luminyra/ward/internal/application/apps"
	"github.com/luminyra/ward/internal/domain/app"
	"github.com/luminyra/ward/internal/domain/challenge"
	"github.com/luminyra/ward/internal/domain/session"
	"google.golang.org/protobuf/types/known/durationpb"
)

// addPolicies shows how the app's users sign in, with the deployment's values
// where the app sets none.
func (s *AppServer) addPolicies(out *appv1.App, a *app.App) {
	passwords, codes := a.PasswordPolicy(), a.CodePolicy()
	out.PasswordPolicy = &appv1.PasswordPolicy{
		MinLength:   int32(passwords.MinLength), //nolint:gosec // At most user.MostPasswordLength.
		BreachCheck: s.defaults.Breaches && !passwords.AllowBreached, BreachCheckAvailable: s.defaults.Breaches,
	}
	own := a.AccountRates()
	rates := own.Or(s.defaults.Accounts)
	out.AccountRates = &appv1.AccountRates{
		LoginPerSource: rateToProto(rates.Login.PerSource), LoginPerAccount: rateToProto(rates.Login.PerAccount),
		MailPerSource: rateToProto(rates.Mail.PerSource), MailPerAccount: rateToProto(rates.Mail.PerAccount),
		LoginCustomized: own.Login.Set(), MailCustomized: own.Mail.Set(),
	}
	times := a.SessionTimes().Or(s.defaults.Sessions)
	out.SessionPolicy = &appv1.SessionPolicy{
		Idle: durationpb.New(times.Idle), Lifetime: durationpb.New(times.Lifetime), Customized: a.SessionTimes().Set(),
	}
	out.CodePolicy = &appv1.CodePolicy{
		Lifetime: durationpb.New(codes.Lifetime), MaxAttempts: int32(codes.MaxAttempts), //nolint:gosec // At most challenge.MostAttempts.
	}
	out.DeviceLoginLifetime = durationpb.New(a.DeviceLoginLifetime())
	out.TextRate = &appv1.TextRate{PerApp: rateToProto(s.defaults.Texts), Customized: a.TextRate() != app.Rate{}}
	if out.GetTextRate().GetCustomized() {
		out.TextRate.PerApp = rateToProto(a.TextRate())
	}
}

func rateToProto(r app.Rate) *appv1.Rate {
	return &appv1.Rate{Max: int32(min(r.Max, math.MaxInt32)), Window: durationpb.New(r.Window)} //nolint:gosec // Bounded here.
}

func rateOf(r *appv1.Rate) app.Rate {
	return app.Rate{Max: int(r.GetMax()), Window: r.GetWindow().AsDuration()}
}

func (s *AppServer) SetPasswordPolicy(ctx context.Context, req *appv1.SetPasswordPolicyRequest) (*appv1.App, error) {
	id, err := app.ParseID(req.GetAppId())
	if err != nil {
		return nil, err
	}
	a, err := s.apps.SetPasswordPolicy(ctx, id, apps.PasswordRules{MinLength: int(req.GetMinLength()), BreachCheck: req.BreachCheck})
	if err != nil {
		return nil, err
	}
	return s.toProto(a), nil
}

func (s *AppServer) SetAccountRates(ctx context.Context, req *appv1.SetAccountRatesRequest) (*appv1.App, error) {
	id, err := app.ParseID(req.GetAppId())
	if err != nil {
		return nil, err
	}
	a, err := s.apps.SetAccountRates(ctx, id, app.AccountRates{
		Login: app.RatePair{PerSource: rateOf(req.GetLoginPerSource()), PerAccount: rateOf(req.GetLoginPerAccount())},
		Mail:  app.RatePair{PerSource: rateOf(req.GetMailPerSource()), PerAccount: rateOf(req.GetMailPerAccount())},
	})
	if err != nil {
		return nil, err
	}
	return s.toProto(a), nil
}

func (s *AppServer) SetSessionPolicy(ctx context.Context, req *appv1.SetSessionPolicyRequest) (*appv1.App, error) {
	id, err := app.ParseID(req.GetAppId())
	if err != nil {
		return nil, err
	}
	a, err := s.apps.SetSessionTimes(ctx, id, session.Times{Idle: req.GetIdle().AsDuration(), Lifetime: req.GetLifetime().AsDuration()})
	if err != nil {
		return nil, err
	}
	return s.toProto(a), nil
}

func (s *AppServer) SetCodePolicy(ctx context.Context, req *appv1.SetCodePolicyRequest) (*appv1.App, error) {
	id, err := app.ParseID(req.GetAppId())
	if err != nil {
		return nil, err
	}
	a, err := s.apps.SetCodePolicy(ctx, id, challenge.Policy{Lifetime: req.GetLifetime().AsDuration(), MaxAttempts: int(req.GetMaxAttempts())})
	if err != nil {
		return nil, err
	}
	return s.toProto(a), nil
}

func (s *AppServer) SetDeviceLoginLifetime(ctx context.Context, req *appv1.SetDeviceLoginLifetimeRequest) (*appv1.App, error) {
	id, err := app.ParseID(req.GetAppId())
	if err != nil {
		return nil, err
	}
	a, err := s.apps.SetDeviceLoginLifetime(ctx, id, req.GetLifetime().AsDuration())
	if err != nil {
		return nil, err
	}
	return s.toProto(a), nil
}

func (s *AppServer) SetTextRate(ctx context.Context, req *appv1.SetTextRateRequest) (*appv1.App, error) {
	id, err := app.ParseID(req.GetAppId())
	if err != nil {
		return nil, err
	}
	a, err := s.apps.SetTextRate(ctx, id, rateOf(req.GetPerApp()))
	if err != nil {
		return nil, err
	}
	return s.toProto(a), nil
}
