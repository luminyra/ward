package user

import (
	"errors"
	"strings"
	"testing"
	"time"
	"uuid"

	"github.com/luminyra/veto"
)

func reasons(t *testing.T, err error) []string {
	t.Helper()
	ve, ok := errors.AsType[*veto.Error](err)
	if !ok {
		t.Fatalf("got %v, want a veto error", err)
	}
	var out []string
	for _, v := range ve.Violations {
		out = append(out, v.Field+":"+v.Reason)
	}
	return out
}

func TestParseEmail(t *testing.T) {
	e, err := ParseEmail("  Ada@Example.test ")
	if err != nil || e.String() != "Ada@Example.test" {
		t.Fatalf("ParseEmail kept %q, %v", e, err)
	}
	for _, bad := range []string{"", "   ", "not-an-address"} {
		if _, err := ParseEmail(bad); err == nil {
			t.Fatalf("ParseEmail(%q) accepted an invalid address", bad)
		}
	}
}

func TestPasswordPolicy(t *testing.T) {
	email, _ := ParseEmail("person@example.org")
	for _, value := range []string{
		strings.Repeat("界", 10),
		strings.Repeat("界", 128),
		"long password with spaces",
	} {
		p, err := NewPassword(PasswordPolicy{}, value, email.Identifier())
		if err != nil || p.Plain() != value {
			t.Fatalf("valid password %q was rejected", value)
		}
	}
	for _, tc := range []struct {
		value  string
		reason string
	}{
		{strings.Repeat("界", 9), "TOO_SHORT"},
		{strings.Repeat("界", 129), "TOO_LONG"},
		{"long enough\nwith control", "PRINTABLE"},
		{"long enough\xff", "PRINTABLE"},
		{"perſon@Example.org", "PASSWORD_EQUALS_IDENTIFIER"},
	} {
		_, err := NewPassword(PasswordPolicy{}, tc.value, email.Identifier())
		got := reasons(t, err)
		if len(got) != 1 || got[0] != "password:"+tc.reason || strings.Contains(err.Error(), tc.value) {
			t.Fatalf("%s: got %v", tc.reason, got)
		}
	}
}

func TestPasswordPolicyLength(t *testing.T) {
	policy := PasswordPolicy{MinLength: 14}
	if _, err := NewPassword(policy, strings.Repeat("x", 13)); err == nil || reasons(t, err)[0] != "password:TOO_SHORT" {
		t.Fatalf("one character short: %v", err)
	}
	if _, err := NewPassword(policy, strings.Repeat("x", 14)); err != nil {
		t.Fatal(err)
	}
	for length, valid := range map[int]bool{-1: false, 0: true, 7: false, 8: true, 64: true, 65: false} {
		if err := (PasswordPolicy{MinLength: length}).Validate(); (err == nil) != valid {
			t.Errorf("a least length of %d: %v", length, err)
		}
	}
}

func TestRegister(t *testing.T) {
	email, _ := ParseEmail("ada@example.test")
	id, appID, now := uuid.NewV7(), uuid.NewV7(), time.Now()
	u, err := Register(id, appID, email.Identifier(), "  Ada  ", "hash", now)
	if err != nil {
		t.Fatal(err)
	}
	if u.ID() != id || u.PoolID() != appID || u.Email() != email || u.DisplayName() != "Ada" ||
		u.PasswordHash() != "hash" || u.Status() != Active || u.EmailVerified() || !u.CreatedAt().Equal(now) {
		t.Fatal("Register did not keep its inputs")
	}
	if _, err := Register(id, appID, email.Identifier(), strings.Repeat("x", 101), "hash", now); err == nil {
		t.Fatal("an overlong display name was accepted")
	}
	if _, err := Register(id, appID, email.Identifier(), "Ada", "", now); err == nil {
		t.Fatal("a user without a password hash was created")
	}
}

func TestUserLifecycle(t *testing.T) {
	now := time.Now()
	email, _ := ParseEmail("ada@example.com")
	u, err := Register(uuid.NewV7(), uuid.NewV7(), email.Identifier(), "Ada", "hash", now)
	if err != nil {
		t.Fatal(err)
	}
	if !u.CanSignIn() || u.EmailVerified() {
		t.Fatal("a new user should sign in with an unverified address")
	}
	u.VerifyEmail(now)
	u.VerifyEmail(now.Add(time.Hour))
	if !u.EmailVerified() || !u.Claims()[0].VerifiedAt.Equal(now) {
		t.Fatal("the first verification time was not kept")
	}
	if err := u.ChangePassword(""); err == nil || u.PasswordHash() != "hash" {
		t.Fatal("an empty hash replaced the password")
	}
	if err := u.ChangePassword("new"); err != nil || u.PasswordHash() != "new" {
		t.Fatal("the password did not change")
	}
	claims := []Claim{{Identifier: RestoreEmail("ada@example.com").Identifier()}}
	disabled := Restore(u.ID(), u.PoolID(), claims, "Ada", "new", Disabled, now)
	if disabled.CanSignIn() || disabled.Email() != email || disabled.Status() != Disabled {
		t.Fatal("Restore did not keep its inputs")
	}
}

func TestClaimsOwnVerificationTimes(t *testing.T) {
	now := time.Now()
	verified := now
	u := Restore(uuid.NewV7(), uuid.NewV7(), []Claim{{Identifier: RestoreIdentifier(EmailKind, "ada@shop.test"), VerifiedAt: &verified}}, "", "", Active, now)
	verified = time.Time{}
	*u.Claims()[0].VerifiedAt = time.Time{}
	c, _ := u.Claim(EmailKind)
	if !c.VerifiedAt.Equal(now) {
		t.Fatal("the verification time was overwritten")
	}
	*c.VerifiedAt = time.Time{}
	if !u.Claims()[0].VerifiedAt.Equal(now) {
		t.Fatal("Claim shares a timestamp")
	}
}
