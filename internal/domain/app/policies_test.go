package app

import (
	"errors"
	"slices"
	"testing"
	"time"
	"uuid"

	"github.com/luminyra/veto"
	"github.com/luminyra/ward/internal/domain/challenge"
	"github.com/luminyra/ward/internal/domain/devicelogin"
	"github.com/luminyra/ward/internal/domain/session"
)

func fieldsOf(err error) []string {
	var fields []string
	if invalid, ok := errors.AsType[*veto.Error](err); ok {
		for _, v := range invalid.Violations {
			fields = append(fields, v.Field)
		}
	}
	return fields
}

func TestAccountRates(t *testing.T) {
	a, err := New(uuid.NewV7(), "Shop", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	hour := func(n int) Rate { return Rate{Max: n, Window: time.Hour} }
	deployment := AccountRates{Login: RatePair{hour(10), hour(50)}, Mail: RatePair{hour(3), hour(6)}}
	if got := a.AccountRates().Or(deployment); got != deployment {
		t.Fatalf("a new app has %+v", got)
	}
	own := AccountRates{Login: RatePair{hour(5), hour(20)}}
	if err := a.SetAccountRates(own); err != nil {
		t.Fatal(err)
	}
	if got := a.AccountRates().Or(deployment); got.Login != own.Login || got.Mail != deployment.Mail {
		t.Fatalf("got %+v", got)
	}
	for _, tc := range []struct {
		rates AccountRates
		want  []string
	}{
		{AccountRates{Login: RatePair{PerSource: hour(5)}}, []string{"login_per_account.max", "login_per_account.window"}},
		{AccountRates{Login: RatePair{hour(51), hour(200)}}, []string{"login_per_source.max"}},
		{AccountRates{Login: RatePair{hour(40), hour(30)}}, []string{"login_per_account.max"}},
		{AccountRates{Login: RatePair{Rate{5, time.Minute}, hour(50)}}, []string{"login_per_source.window"}},
		{AccountRates{Mail: RatePair{hour(21), hour(61)}}, []string{"mail_per_source.max", "mail_per_account.max"}},
	} {
		if got := fieldsOf(a.SetAccountRates(tc.rates)); !slices.Equal(got, tc.want) {
			t.Errorf("%+v: got %v, want %v", tc.rates, got, tc.want)
		}
	}
	if a.AccountRates() != own {
		t.Fatal("refused rates were set")
	}
}

func TestAppPolicies(t *testing.T) {
	a, err := New(uuid.NewV7(), "Shop", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if a.SessionTimes().Set() || a.CodePolicy() != (challenge.Policy{Lifetime: challenge.Lifetime, MaxAttempts: challenge.MaxAttempts}) ||
		a.DeviceLoginLifetime() != devicelogin.Lifetime || a.TextRate() != (Rate{}) {
		t.Fatal("a new app has policies of its own")
	}
	for name, err := range map[string]error{
		"session times":  a.SetSessionTimes(session.Times{Idle: time.Hour, Lifetime: 24 * time.Hour}),
		"codes":          a.SetCodePolicy(challenge.Policy{Lifetime: 30 * time.Minute}),
		"device logins":  a.SetDeviceLoginLifetime(10 * time.Minute),
		"texts":          a.SetTextRate(Rate{Max: 100, Window: time.Minute}),
		"default device": a.SetDeviceLoginLifetime(5 * time.Minute),
	} {
		if err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	if got := a.CodePolicy(); got.Lifetime != 30*time.Minute || got.MaxAttempts != challenge.MaxAttempts {
		t.Errorf("codes: %+v", got)
	}
	for name, err := range map[string]error{
		"a code for an hour":         a.SetCodePolicy(challenge.Policy{Lifetime: time.Hour}),
		"a code for 90 seconds":      a.SetCodePolicy(challenge.Policy{Lifetime: 90 * time.Second}),
		"eleven tries":               a.SetCodePolicy(challenge.Policy{MaxAttempts: 11}),
		"two tries":                  a.SetCodePolicy(challenge.Policy{MaxAttempts: 2}),
		"a device login for 11 min":  a.SetDeviceLoginLifetime(11 * time.Minute),
		"a device login in the past": a.SetDeviceLoginLifetime(-time.Minute),
		"no texts at all":            a.SetTextRate(Rate{Window: time.Hour}),
		"texts counted for two days": a.SetTextRate(Rate{Max: 1, Window: 48 * time.Hour}),
		"sessions of half an hour":   a.SetSessionTimes(session.Times{Idle: 30 * time.Minute, Lifetime: time.Hour}),
	} {
		if len(fieldsOf(err)) == 0 {
			t.Errorf("%s was accepted", name)
		}
	}
}
