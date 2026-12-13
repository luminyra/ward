package jwt

import (
	"strings"
	"testing"
	"time"
	"uuid"

	"github.com/luminyra/seal"
	"github.com/luminyra/ward/internal/application/session/command"
	"github.com/luminyra/ward/pkg/clock"
)

func TestIssuer(t *testing.T) {
	key, err := seal.GenerateKey("EdDSA")
	if err != nil {
		t.Fatal(err)
	}
	ring, err := seal.NewKeyRing(key)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	issuer, err := NewIssuer("https://auth.example.test", ring, 15*time.Minute, clock.Fixed(now))
	if err != nil {
		t.Fatal(err)
	}
	claims := command.AccessToken{AppID: uuid.NewV7(), UserID: uuid.NewV7(), SessionID: uuid.NewV7(), Email: "ada@example.test", EmailVerified: true}
	signed, expiresAt, err := issuer.Issue(t.Context(), claims)
	if err != nil {
		t.Fatal(err)
	}
	if !expiresAt.Equal(now.Truncate(time.Second).Add(15 * time.Minute)) {
		t.Fatalf("expires at %v", expiresAt)
	}
	verifier, err := seal.NewVerifier(seal.VerifierConfig{
		Issuer: "https://auth.example.test", Audience: []string{claims.AppID.String()}, Keys: ring,
		Now: func() time.Time { return now },
	})
	if err != nil {
		t.Fatal(err)
	}
	got, err := verifier.Verify(t.Context(), signed)
	if err != nil {
		t.Fatal(err)
	}
	if got.Subject != claims.UserID.String() || !got.ExpiresAt.Equal(expiresAt) ||
		!strings.Contains(string(got.Raw["sid"]), claims.SessionID.String()) || string(got.Raw["email_verified"]) != "true" {
		t.Fatalf("got %+v", got)
	}
	if _, err := NewIssuer("", ring, time.Minute, clock.Fixed(now)); err == nil {
		t.Fatal("an empty issuer was accepted")
	}
}
