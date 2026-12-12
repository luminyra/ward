package token

import (
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"strings"
	"testing"
	"time"
	"uuid"

	"github.com/luminyra/seal"
	"github.com/luminyra/ward/internal/application/session/port"
	"github.com/luminyra/ward/internal/pkg/clock"
)

func pemKey(t *testing.T, key any) string {
	t.Helper()
	der, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	return string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}))
}

func TestParseKeys(t *testing.T) {
	ec, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	_, ed, _ := ed25519.GenerateKey(rand.Reader)
	ring, err := ParseKeys(pemKey(t, ec) + pemKey(t, ed))
	if err != nil {
		t.Fatal(err)
	}
	var jwks struct {
		Keys []struct {
			Kid, Alg string
		}
	}
	if err := json.Unmarshal(ring.JWKS(), &jwks); err != nil || len(jwks.Keys) != 2 {
		t.Fatalf("JWKS: %s, %v", ring.JWKS(), err)
	}
	if active := ring.Active(); active != jwks.Keys[0].Kid && active != jwks.Keys[1].Kid {
		t.Fatal("the active key is not published")
	}

	small, _ := rsa.GenerateKey(rand.Reader, 1024)
	p384, _ := ecdsa.GenerateKey(elliptic.P384(), rand.Reader)
	ecDER, _ := x509.MarshalECPrivateKey(ec)
	for name, data := range map[string]string{
		"empty":       "",
		"not PEM":     "nope",
		"SEC 1 block": string(pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: ecDER})),
		"garbled":     string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: []byte("x")})),
		"small RSA":   pemKey(t, small),
		"P-384":       pemKey(t, p384),
		"duplicate":   pemKey(t, ec) + pemKey(t, ec),
	} {
		if _, err := ParseKeys(data); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	big, _ := rsa.GenerateKey(rand.Reader, 2048)
	if _, err := ParseKeys(pemKey(t, big)); err != nil {
		t.Fatalf("RSA: %v", err)
	}
}

func TestIssuer(t *testing.T) {
	_, ed, _ := ed25519.GenerateKey(rand.Reader)
	ring, err := ParseKeys(pemKey(t, ed))
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	issuer, err := NewIssuer("https://auth.example.test", ring, 15*time.Minute, clock.Fixed(now))
	if err != nil {
		t.Fatal(err)
	}
	claims := port.AccessToken{AppID: uuid.NewV7(), UserID: uuid.NewV7(), SessionID: uuid.NewV7(), Email: "ada@example.test", EmailVerified: true}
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
