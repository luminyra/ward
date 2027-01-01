package app

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"
	"uuid"

	"github.com/luminyra/veto"
	"github.com/luminyra/ward/internal/domain/session"
	"github.com/luminyra/ward/internal/domain/user"
)

func TestParseID(t *testing.T) {
	id := uuid.NewV7()
	if got, err := ParseID(id.String()); err != nil || got != id {
		t.Fatalf("ParseID(%v) = %v, %v", id, got, err)
	}
	for _, bad := range []string{"", "app_" + id.String(), id.String() + "x"} {
		if _, err := ParseID(bad); !errors.Is(err, ErrNotFound) {
			t.Errorf("ParseID(%q) accepted a malformed ID", bad)
		}
	}
}

func TestNew(t *testing.T) {
	id, now := uuid.NewV7(), time.Now()
	a, err := New(id, " Shop ", now)
	if err != nil {
		t.Fatal(err)
	}
	if a.ID() != id || a.Name() != "Shop" || !a.CreatedAt().Equal(now) || len(a.AllowedOrigins()) != 0 {
		t.Fatal("New did not keep its inputs")
	}
	for _, bad := range []string{"  ", strings.Repeat("x", 101)} {
		if _, err := New(id, bad, now); err == nil {
			t.Fatalf("New accepted name %q", bad)
		}
	}
	restored := Restore(id, "Shop", []Origin{"https://a.example"}, EmailLinks{}, now)
	if restored.Name() != "Shop" || len(restored.AllowedOrigins()) != 1 {
		t.Fatal("Restore did not keep its inputs")
	}
}

func TestParseOrigin(t *testing.T) {
	for in, want := range map[string]Origin{
		"https://App.Example.com":      "https://app.example.com",
		"https://app.example.com/":     "https://app.example.com",
		"https://app.example.com:443":  "https://app.example.com",
		"https://app.example.com:8443": "https://app.example.com:8443",
		"http://localhost:3000":        "http://localhost:3000",
		"http://127.0.0.1:80":          "http://127.0.0.1",
		"http://[::1]:5173":            "http://[::1]:5173",
		"https://[2001:db8::1]":        "https://[2001:db8::1]",
	} {
		if got, err := ParseOrigin(in); err != nil || got != want {
			t.Errorf("ParseOrigin(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	for _, bad := range []string{
		"", "null", "app.example.com", "http://app.example.com", "ftp://app.example.com",
		"https://app.example.com/path", "https://app.example.com?q", "https://app.example.com#f",
		"https://user@app.example.com", "https://", "https:opaque", "https://app.example.com?",
		"https://a.example.com,b.example.com", "https://*.example.com",
	} {
		if _, err := ParseOrigin(bad); err == nil {
			t.Errorf("ParseOrigin(%q) accepted a non-origin", bad)
		}
	}
}

func TestSetAllowedOrigins(t *testing.T) {
	p, _ := New(uuid.NewV7(), "Shop", time.Now())
	err := p.SetAllowedOrigins([]string{"https://b.example.com", "https://A.example.com", "https://b.example.com:443"})
	want := []Origin{"https://a.example.com", "https://b.example.com"}
	if err != nil || !slices.Equal(p.AllowedOrigins(), want) {
		t.Fatalf("got %v, %v", p.AllowedOrigins(), err)
	}

	err = p.SetAllowedOrigins([]string{"https://ok.example.com", "http://bad.example.com"})
	if ve, ok := errors.AsType[*veto.Error](err); !ok || len(ve.Violations) != 1 || ve.Violations[0].Field != "allowed_origins[1]" {
		t.Fatalf("got %v, want one violation on allowed_origins[1]", err)
	}
	if !slices.Equal(p.AllowedOrigins(), want) {
		t.Fatal("a rejected update changed the origins")
	}

	many := make([]string, MaxOrigins+1)
	for i := range many {
		many[i] = "https://a.example.com"
	}
	if err := p.SetAllowedOrigins(many); err == nil {
		t.Fatal("too many origins were accepted")
	}
	if err := p.SetAllowedOrigins(nil); err != nil || len(p.AllowedOrigins()) != 0 {
		t.Fatal("origins could not be cleared")
	}
}

func TestParseLink(t *testing.T) {
	for in, want := range map[string]Link{
		"":                                      "",
		" https://app.example.com/verify ":      "https://app.example.com/verify", //nolint:gocritic // the spaces are trimmed
		"https://app.example.com/reset?lang=en": "https://app.example.com/reset?lang=en",
		"http://localhost:3000/verify-email":    "http://localhost:3000/verify-email",
		"https://app.example.com/a%20b?x=1&y=2": "https://app.example.com/a%20b?x=1&y=2",
	} {
		if got, err := ParseLink(in); err != nil || got != want {
			t.Errorf("ParseLink(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	for _, bad := range []string{
		"app.example.com/verify", "http://app.example.com/verify", "ftp://app.example.com",
		"https://user@app.example.com/", "https://app.example.com/#frag", "https://app.example.com/?token=x",
		"https:opaque", "https://app.example.com/" + strings.Repeat("x", 2000), "https://app.example.com/?%zz",
	} {
		if _, err := ParseLink(bad); err == nil {
			t.Errorf("ParseLink(%q) accepted a bad link", bad)
		}
	}
	link, _ := ParseLink("https://app.example.com/reset?lang=en")
	if got := link.With("a/b+c"); got != "https://app.example.com/reset?lang=en&token=a%2Fb%2Bc" {
		t.Fatalf("With = %q", got)
	}
}

func TestSetEmailLinks(t *testing.T) {
	a, _ := New(uuid.NewV7(), "Shop", time.Now())
	if err := a.SetEmailLinks("https://shop.example.com/verify", "https://shop.example.com/reset", "https://shop.example.com/email"); err != nil {
		t.Fatal(err)
	}
	want := EmailLinks{
		VerifyEmail: "https://shop.example.com/verify", ResetPassword: "https://shop.example.com/reset",
		ChangeEmail: "https://shop.example.com/email",
	}
	if a.EmailLinks() != want {
		t.Fatalf("got %+v", a.EmailLinks())
	}
	err := a.SetEmailLinks("nope", "also nope", "")
	if ve, ok := errors.AsType[*veto.Error](err); !ok || len(ve.Violations) != 2 || a.EmailLinks() != want {
		t.Fatalf("got %v; want two violations and no change", err)
	}
	if err := a.SetEmailLinks("", "", ""); err != nil || a.EmailLinks() != (EmailLinks{}) {
		t.Fatal("links could not be cleared")
	}
}

func TestSetLoginPolicy(t *testing.T) {
	a, err := New(uuid.NewV7(), "Shop", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if p := a.LoginPolicy(); len(p.Rules) != 0 || p.MaxSessions != 0 {
		t.Fatalf("a new app has the policy %+v", p)
	}
	rules := []session.PlatformRule{{Platform: session.Web, Conflict: session.Allow}, {Platform: session.Android, Conflict: session.Replace}}
	if err := a.SetLoginPolicy(session.LoginPolicy{Rules: rules, MaxSessions: 3}); err != nil {
		t.Fatal(err)
	}
	got := a.LoginPolicy()
	if got.MaxSessions != 3 || !slices.Equal(got.Rules, []session.PlatformRule{rules[1], rules[0]}) {
		t.Fatalf("got %+v", got)
	}
	got.Rules[0].Conflict = session.Reject
	if a.LoginPolicy().Rules[0].Conflict != session.Replace {
		t.Fatal("the policy read could change the app's")
	}
	if err := a.SetLoginPolicy(session.LoginPolicy{MaxSessions: -1}); err == nil || a.LoginPolicy().MaxSessions != 3 {
		t.Fatalf("an invalid policy: %v", err)
	}
}

// Every kind an app signs up has a method that can sign it up.
func TestSignUpNeedsAMethod(t *testing.T) {
	a, err := New(uuid.NewV7(), "Shop", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if !a.SignsIn(Password) || a.SignsIn(Code) {
		t.Fatalf("a new app signs in by %v", a.SignIn())
	}
	refused := func(err error) {
		t.Helper()
		if _, ok := errors.AsType[*veto.Error](err); !ok {
			t.Fatalf("got %v", err)
		}
	}
	refused(a.SetSignUp([]user.Kind{user.PhoneKind}))
	for _, bad := range [][]Method{nil, {"otp"}, {Code, Code}} {
		refused(a.SetSignIn(bad))
	}
	if err := a.SetSignIn([]Method{Code}); err != nil {
		t.Fatal(err)
	}
	refused(a.SetSignUp([]user.Kind{user.UsernameKind}))
	if err := a.SetSignUp([]user.Kind{user.PhoneKind, user.EmailKind}); err != nil {
		t.Fatal(err)
	}
	refused(a.SetSignIn([]Method{Password}))
	if err := a.SetSignIn(Methods); err != nil {
		t.Fatal(err)
	}
	if err := a.SetSignUp([]user.Kind{user.UsernameKind, user.PhoneKind}); err != nil || !a.SignsIn(Code) {
		t.Fatal(err)
	}
}

func TestUsernamePolicy(t *testing.T) {
	a, err := New(uuid.NewV7(), "Shop", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	bad := user.UsernamePolicy{ChangeInterval: -time.Second, Hold: time.Millisecond, Reserved: []string{"admin", "no spaces"}, GivenPrefix: "_shop"}
	invalid, ok := errors.AsType[*veto.Error](a.SetUsernamePolicy(bad))
	var fields []string
	if ok {
		for _, v := range invalid.Violations {
			fields = append(fields, v.Field+":"+v.Reason)
		}
	}
	if !slices.Equal(fields, []string{"change_interval:USERNAME_PERIOD", "hold:USERNAME_PERIOD", "reserved[1]:USERNAME", "given_prefix:USERNAME_PREFIX"}) {
		t.Fatalf("got %v", fields)
	}
	if err := a.SetUsernamePolicy(user.UsernamePolicy{Hold: time.Hour, Reserved: []string{"Official", "admin", "ADMIN"}, GivenPrefix: "Shop_"}); err != nil {
		t.Fatal(err)
	}
	if p := a.UsernamePolicy(); p.Hold != time.Hour || !slices.Equal(p.Reserved, []string{"admin", "official"}) || p.GivenPrefix != "shop_" {
		t.Fatalf("got %+v", p)
	}
}

func TestPasswordPolicy(t *testing.T) {
	a, err := New(uuid.NewV7(), "Shop", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if got := a.PasswordPolicy().MinLength; got != user.DefaultPasswordLength {
		t.Fatalf("a new app asks for %d", got)
	}
	if err := a.SetPasswordPolicy(user.PasswordPolicy{MinLength: 12}); err != nil {
		t.Fatal(err)
	}
	if err := a.SetPasswordPolicy(user.PasswordPolicy{MinLength: 7}); err == nil || a.PasswordPolicy().MinLength != 12 {
		t.Fatalf("7 characters: %v, leaving %d", err, a.PasswordPolicy().MinLength)
	}
	if err := a.SetPasswordPolicy(user.PasswordPolicy{}); err != nil || a.PasswordPolicy().MinLength != user.DefaultPasswordLength {
		t.Fatalf("back to the default: %v, %d", err, a.PasswordPolicy().MinLength)
	}
}
