package oauth

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"
	"uuid"

	"github.com/luminyra/seal"
)

// The verifier and challenge of RFC 7636, appendix B.
const (
	verifier  = "dBjftJeZ4CVP-mB92K27uhbUJU1p1r_wW1gFWFOEjXk"
	challenge = "E9Melhoa2OwvFrEMTJguCHaoeK1t8URWbuGJSstw-cM"
)

func TestCode(t *testing.T) {
	now := time.Now()
	appID := uuid.NewV7()
	const uri = "https://example.com/callback"
	code, plain := NewCode(Grant{AppID: appID, RedirectURI: uri, Challenge: challenge}, now)
	if code.Digest != seal.HashOpaqueToken(plain) || !code.ExpiresAt.Equal(now.Add(CodeLifetime)) {
		t.Fatalf("got %+v", code)
	}
	for name, redeem := range map[string]func(*Code) error{
		"another app":      func(c *Code) error { return c.Redeem(uuid.NewV7(), uri, verifier, now) },
		"another URI":      func(c *Code) error { return c.Redeem(appID, uri+"/", verifier, now) },
		"another verifier": func(c *Code) error { return c.Redeem(appID, uri, strings.Repeat("a", 43), now) },
		"no verifier":      func(c *Code) error { return c.Redeem(appID, uri, "", now) },
		"too late":         func(c *Code) error { return c.Redeem(appID, uri, verifier, now.Add(CodeLifetime)) },
	} {
		fresh := *code
		if err := redeem(&fresh); !errors.Is(err, ErrInvalidGrant) || fresh.Used {
			t.Errorf("%s: %v", name, err)
		}
	}
	if err := code.Redeem(appID, uri, verifier, now); err != nil || !code.Used {
		t.Fatal(err)
	}
	// A reuse is known however late, but only from who could have traded it.
	if err := code.Redeem(appID, uri, verifier, now.Add(time.Hour)); !errors.Is(err, ErrCodeReused) {
		t.Errorf("again: %v", err)
	}
	if err := code.Redeem(appID, uri, "", now); !errors.Is(err, ErrInvalidGrant) {
		t.Errorf("again without the verifier: %v", err)
	}
}

func TestChallenge(t *testing.T) {
	if !ValidChallenge(challenge) || ValidChallenge(challenge[:42]) || ValidChallenge(challenge+"=") || ValidChallenge("") {
		t.Error("ValidChallenge")
	}
	for name, v := range map[string]string{
		"short": verifier[:42], "long": strings.Repeat("a", 129), "a space": verifier[:42] + " ",
	} {
		if VerifierMatches(challenge, v) {
			t.Errorf("%s matched", name)
		}
	}
	if !VerifierMatches(challenge, verifier) {
		t.Error("the RFC's verifier did not match")
	}
}

func TestParseScopes(t *testing.T) {
	got := ParseScopes(" openid  email unknown openid offline_access ")
	if !slices.Equal(got, []string{ScopeOpenID, ScopeEmail, ScopeOfflineAccess}) || ParseScopes("") != nil {
		t.Errorf("got %v", got)
	}
}
