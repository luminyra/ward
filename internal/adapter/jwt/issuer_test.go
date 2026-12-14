package jwt

import (
	"encoding/base64"
	"errors"
	"strings"
	"testing"
	"time"
	"uuid"

	"github.com/luminyra/seal"
	"github.com/luminyra/ward/internal/application/sessions"
	"github.com/luminyra/ward/internal/domain/session"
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
	claims := sessions.AccessToken{
		AppID: uuid.NewV7(), UserID: uuid.NewV7(), SessionID: uuid.NewV7(), Email: "ada@example.test", EmailVerified: true,
		DeviceID: "d-1", Platform: session.IOS,
	}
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
		!strings.Contains(string(got.Raw["sid"]), claims.SessionID.String()) || string(got.Raw["email_verified"]) != "true" ||
		string(got.Raw["device_id"]) != `"d-1"` || string(got.Raw["platform"]) != `"ios"` {
		t.Fatalf("got %+v", got)
	}
	// A session whose client told nothing of its device has no such claims.
	claims.DeviceID, claims.Platform = "", ""
	bare, _, err := issuer.Issue(t.Context(), claims)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := verifier.Verify(t.Context(), bare); err != nil || got.Raw["device_id"] != nil || got.Raw["platform"] != nil {
		t.Fatalf("got %+v, %v", got, err)
	}
	if _, err := NewIssuer("", ring, time.Minute, clock.Fixed(now)); err == nil {
		t.Fatal("an empty issuer was accepted")
	}
}

func TestVerifier(t *testing.T) {
	key, err := seal.GenerateKey("EdDSA")
	if err != nil {
		t.Fatal(err)
	}
	ring, err := seal.NewKeyRing(key)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	const name = "https://auth.example.test"
	issuer, err := NewIssuer(name, ring, 15*time.Minute, clock.Fixed(now))
	if err != nil {
		t.Fatal(err)
	}
	claims := sessions.AccessToken{AppID: uuid.NewV7(), UserID: uuid.NewV7(), SessionID: uuid.NewV7()}
	signed, _, err := issuer.Issue(t.Context(), claims)
	if err != nil {
		t.Fatal(err)
	}
	verifier := NewVerifier(name, ring, clock.Fixed(now))
	got, err := verifier.Verify(t.Context(), signed)
	want := session.Identity{AppID: claims.AppID, UserID: claims.UserID, SessionID: claims.SessionID}
	if err != nil || got != want {
		t.Fatalf("got %+v, %v", got, err)
	}

	parts := strings.Split(signed, ".")
	encode := base64.RawURLEncoding.EncodeToString
	other, _ := seal.GenerateKey("EdDSA")
	foreignRing, err := seal.NewKeyRing(other)
	if err != nil {
		t.Fatal(err)
	}
	foreign, _ := NewIssuer(name, foreignRing, 15*time.Minute, clock.Fixed(now))
	forged, _, _ := foreign.Issue(t.Context(), claims)
	for label, token := range map[string]string{
		"not a JWT":          "a.b",
		"not base64":         "a.!!.c",
		"not JSON":           "a." + encode([]byte("x")) + ".c",
		"no audience":        "a." + encode([]byte("{}")) + ".c",
		"two audiences":      "a." + encode([]byte(`{"aud":["a","b"]}`)) + ".c",
		"another audience":   parts[0] + "." + encode([]byte(`{"aud":"`+uuid.NewV7().String()+`"}`)) + "." + parts[2],
		"another key":        forged,
		"an altered payload": parts[0] + "." + encode([]byte(`{"aud":["`+claims.AppID.String()+`"]}`)) + "." + parts[2],
	} {
		if _, err := verifier.Verify(t.Context(), token); !errors.Is(err, session.ErrInvalidAccessToken) {
			t.Errorf("%s: got %v, want ErrInvalidAccessToken", label, err)
		}
	}
	if _, err := NewVerifier("https://elsewhere.test", ring, clock.Fixed(now)).Verify(t.Context(), signed); !errors.Is(err, session.ErrInvalidAccessToken) {
		t.Errorf("another issuer: %v", err)
	}
	if _, err := NewVerifier(name, ring, clock.Fixed(now.Add(time.Hour))).Verify(t.Context(), signed); !errors.Is(err, session.ErrInvalidAccessToken) {
		t.Errorf("expired: %v", err)
	}
}
