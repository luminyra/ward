package session

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/luminyra/veto"
)

// fields returns the fields that err finds fault with, in order.
func fields(err error) []string {
	invalid, ok := errors.AsType[*veto.Error](err)
	if !ok {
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

// A token is what every provider's are made of, so that its size in bytes is
// bounded and it holds nothing a database refuses.
func TestValidatePushToken(t *testing.T) {
	if err := ValidatePushToken(WNS, "https://x.notify.windows.com/?t=a%2Bb"); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"", "a b", "a\x00b", "tok\n", "é", strings.Repeat("界", 2048), strings.Repeat("t", 2049)} {
		if got := fields(ValidatePushToken(FCM, bad)); !slices.Equal(got, []string{"token"}) {
			t.Errorf("%.20q: got %v", bad, got)
		}
	}
	if got := fields(ValidatePushToken("huawei", "t")); !slices.Equal(got, []string{"provider"}) {
		t.Fatalf("got %v", got)
	}
}
