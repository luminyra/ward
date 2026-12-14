package user

import (
	"slices"
	"testing"
	"time"
	"uuid"
)

func TestParseIdentifierTellsTheKindByItsForm(t *testing.T) {
	for input, want := range map[string]Identifier{
		" Ada@Example.test ": {EmailKind, "Ada@Example.test"},
		" +8613800138000":    {PhoneKind, "+8613800138000"},
		"Ada.Lovelace-1_x ":  {UsernameKind, "Ada.Lovelace-1_x"},
	} {
		if got, err := ParseIdentifier(input); err != nil || got != want {
			t.Errorf("ParseIdentifier(%q) = %+v, %v; want %+v", input, got, err, want)
		}
	}
	for input, reason := range map[string]string{
		"":              "REQUIRED",
		"@example.test": "EMAIL",
		"+0123456789":   "PHONE",
		"+86 138":       "PHONE",
		"ab":            "USERNAME",
		"1ada":          "USERNAME",
		"ada lovelace":  "USERNAME",
	} {
		_, err := ParseIdentifier(input)
		if err == nil {
			t.Errorf("ParseIdentifier(%q) accepted it", input)
		} else if got := reasons(t, err); !slices.Equal(got, []string{"identifier:" + reason}) {
			t.Errorf("ParseIdentifier(%q): %v, want %s", input, got, reason)
		}
	}
	if _, err := ParseUsername("x"); !slices.Equal(reasons(t, err), []string{"username:USERNAME"}) {
		t.Errorf("ParseUsername: %v", err)
	}
	if _, err := ParsePhone("13800138000"); !slices.Equal(reasons(t, err), []string{"phone:PHONE"}) {
		t.Errorf("ParsePhone: %v", err)
	}
}

func TestValidateKinds(t *testing.T) {
	for _, good := range [][]Kind{{EmailKind}, {UsernameKind}, {UsernameKind, EmailKind}} {
		if err := ValidateKinds(good); err != nil {
			t.Errorf("%v: %v", good, err)
		}
	}
	// A number cannot be signed up with until it can be proven.
	for _, bad := range [][]Kind{nil, {PhoneKind}, {"nickname"}, {EmailKind, EmailKind}} {
		if ValidateKinds(bad) == nil {
			t.Errorf("%v was accepted", bad)
		}
	}
}

func TestUserIdentifiers(t *testing.T) {
	now := time.Now()
	name, err := ParseUsername("Ada")
	if err != nil {
		t.Fatal(err)
	}
	u, err := Register(uuid.NewV7(), uuid.NewV7(), name, "", "hash", now)
	if err != nil {
		t.Fatal(err)
	}
	if !u.Email().IsZero() || u.Phone() != "" || u.Username() != "Ada" || u.Handle() != name {
		t.Fatalf("a user with a username alone: %+v", u.Claims())
	}
	u.VerifyEmail(now)
	if u.EmailVerified() {
		t.Fatal("an address the user does not have was verified")
	}

	// A copy taken before a change stays as it was.
	before := *u
	u.ChangeEmail(RestoreEmail("ada@example.test"), now)
	if !before.Email().IsZero() || u.Email().String() != "ada@example.test" || !u.EmailVerified() {
		t.Fatalf("before %+v, after %+v", before.Claims(), u.Claims())
	}
	if u.Handle().Kind() != EmailKind || u.Username() != "Ada" {
		t.Fatalf("the address should be the handle: %+v", u.Claims())
	}
	if err := u.SetUsername(u.Handle()); err == nil {
		t.Fatal("an address was set as a username")
	}
	other, _ := ParseUsername("countess")
	if err := u.SetUsername(other); err != nil || u.Username() != "countess" || len(u.Claims()) != 2 {
		t.Fatalf("SetUsername: %+v, %v", u.Claims(), err)
	}

	imported, err := Import(uuid.NewV7(), u.PoolID(), []Claim{
		{Identifier: RestoreIdentifier(PhoneKind, "+8613800138000"), VerifiedAt: &now},
		{Identifier: Email{}.Identifier()},
	}, "", "", now)
	if err != nil || len(imported.Claims()) != 1 || !imported.PhoneVerified() || imported.Phone() != "+8613800138000" {
		t.Fatalf("Import: %v", err)
	}
	if _, err := Import(uuid.NewV7(), u.PoolID(), nil, "", "", now); err == nil {
		t.Fatal("a user without an identifier was imported")
	}
}
