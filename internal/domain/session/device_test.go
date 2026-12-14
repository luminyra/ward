package session

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"
	"uuid"

	"github.com/luminyra/veto"
)

// fields returns the fields that err finds fault with, in order.
func fields(err error) []string {
	var invalid *veto.Error
	if !errors.As(err, &invalid) {
		return nil
	}
	var names []string
	for _, v := range invalid.Violations {
		names = append(names, v.Field)
	}
	return names
}

func TestDeviceValidate(t *testing.T) {
	for _, ok := range []Device{
		{},
		{ID: "6f1c2a9e-1b6e-4c35-9f43-7f0b2f6f1d11", Platform: IOS, Name: "Ada's iPhone", Model: "iPhone16,2", AppVersion: "1.4.0 (812)"},
		{Platform: Other},
	} {
		if err := ok.Validate(); err != nil {
			t.Errorf("%+v: %v", ok, err)
		}
	}
	bad := Device{
		ID: "has space", Platform: "symbian", Name: "a\x00b", Model: strings.Repeat("m", 101), AppVersion: strings.Repeat("1", 51),
	}
	if got := fields(bad.Validate()); !slices.Equal(got, []string{"device_id", "platform", "name", "model", "app_version"}) {
		t.Fatalf("got %v", got)
	}
	if got := fields(Device{ID: strings.Repeat("x", 129)}.Validate()); !slices.Equal(got, []string{"device_id"}) {
		t.Fatalf("a long ID: %v", got)
	}
}

func TestPushTargetValidate(t *testing.T) {
	for _, ok := range []PushTarget{
		{Provider: APNs, Token: "00fc13ad", Environment: Sandbox},
		{Provider: APNsVoIP, Token: "00fc13ad", Environment: Production},
		{Provider: FCM, Token: "registration:token"},
		{Provider: WNS, Token: "https://db5p.notify.windows.com/?token=AwYAAA"},
	} {
		if err := ok.Validate(); err != nil {
			t.Errorf("%+v: %v", ok, err)
		}
	}
	for want, bad := range map[string]PushTarget{
		"provider":    {Provider: "huawei", Token: "t"},
		"token":       {Provider: FCM, Token: "a b"},
		"environment": {Provider: APNs, Token: "t"},
	} {
		if got := fields(bad.Validate()); !slices.Equal(got, []string{want}) {
			t.Errorf("%s: got %v", want, got)
		}
	}
	if got := fields(PushTarget{Provider: FCM, Environment: Sandbox}.Validate()); !slices.Equal(got, []string{"token", "environment"}) {
		t.Fatalf("got %v", got)
	}
	if got := fields(PushTarget{Provider: WNS, Token: strings.Repeat("t", 2049)}.Validate()); !slices.Equal(got, []string{"token"}) {
		t.Fatalf("a long token: %v", got)
	}
}

func TestPush(t *testing.T) {
	s, _ := Start(uuid.NewV7(), uuid.NewV7(), uuid.NewV7(), t0, policy)
	s.SetDevice(Device{ID: "d", Platform: Android})
	target := PushTarget{Provider: FCM, Token: "t"}
	s.SetPush(target, t0.Add(time.Minute))
	if s.Push() != target || !s.PushSetAt().Equal(t0.Add(time.Minute)) || s.Device().Platform != Android {
		t.Fatal("the push target was not kept")
	}
	s.SetPush(PushTarget{}, t0.Add(2*time.Minute))
	if !s.Push().IsZero() || !s.PushSetAt().IsZero() {
		t.Fatal("clearing kept the target")
	}
	s.SetPush(target, t0)
	s.End(t0.Add(time.Hour), Logout)
	if !s.Push().IsZero() || s.EndReason() != Logout {
		t.Fatal("ending kept the target")
	}
	s.SetPush(target, t0.Add(2*time.Hour))
	if !s.Push().IsZero() {
		t.Fatal("an ended session took a target")
	}
}
