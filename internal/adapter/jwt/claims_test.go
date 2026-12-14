package jwt

import (
	"testing"
	"time"
	"uuid"

	"github.com/luminyra/seal"
	"github.com/luminyra/ward/internal/application/sessions"
	"github.com/luminyra/ward/pkg/clock"
)

// Only the identifiers a user has are claimed, in OpenID Connect's names.
func TestClaimsOfAnAccountWithoutAnAddress(t *testing.T) {
	key, err := seal.GenerateKey("EdDSA")
	if err != nil {
		t.Fatal(err)
	}
	ring, err := seal.NewKeyRing(key)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	issuer, err := NewIssuer("https://auth.example.test", keysOf(t, ring), time.Minute, clock.Fixed(now))
	if err != nil {
		t.Fatal(err)
	}
	app := uuid.NewV7()
	signed, _, err := issuer.Issue(t.Context(), sessions.AccessToken{
		AppID: app, UserID: uuid.NewV7(), SessionID: uuid.NewV7(), Username: "countess", Phone: "+8613800138000", PhoneVerified: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	verifier, err := seal.NewVerifier(seal.VerifierConfig{
		Issuer: "https://auth.example.test", Audience: []string{app.String()}, Keys: ring, Now: func() time.Time { return now },
	})
	if err != nil {
		t.Fatal(err)
	}
	got, err := verifier.Verify(t.Context(), signed)
	if err != nil {
		t.Fatal(err)
	}
	for claim, want := range map[string]string{
		"preferred_username": `"countess"`, "phone_number": `"+8613800138000"`, "phone_number_verified": "true",
		"email": "", "email_verified": "",
	} {
		if string(got.Raw[claim]) != want {
			t.Errorf("%s = %s, want %s", claim, got.Raw[claim], want)
		}
	}
}
