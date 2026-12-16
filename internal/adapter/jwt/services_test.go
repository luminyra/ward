package jwt

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/luminyra/seal"
	"github.com/luminyra/ward/pkg/clock"
)

func hashOf(secret string) string {
	sum := sha256.Sum256([]byte(secret))
	return hex.EncodeToString(sum[:])
}

func TestServices(t *testing.T) {
	key, _ := seal.GenerateKey("ES256")
	ring, _ := seal.NewKeyRing(key)
	now := time.Now()
	clk := &movable{now}
	services, err := NewServices("https://auth.test", keysOf(t, ring), "test.internal", 5*time.Minute, []ServiceAccount{
		{Name: "coffer", SecretHash: hashOf("s3cret"), Audiences: []string{"ward", "atoll"}, Scopes: []string{"a", "b"}},
	}, clk)
	if err != nil || !services.Supported() {
		t.Fatal(err)
	}
	verify := func(token, audience string) *seal.Claims {
		t.Helper()
		v, err := seal.NewVerifier(seal.VerifierConfig{Issuer: "https://auth.test", Audience: []string{audience}, Keys: ring, Types: []string{seal.AccessTokenType}, Now: clk.Now})
		if err != nil {
			t.Fatal(err)
		}
		claims, err := v.Verify(t.Context(), token)
		if err != nil {
			t.Fatal(err)
		}
		return claims
	}
	token, ttl, scopes, err := services.Issue(t.Context(), "coffer", "s3cret", "", "")
	if err != nil || ttl != 5*time.Minute || !slices.Equal(scopes, []string{"a", "b"}) {
		t.Fatal(err, ttl, scopes)
	}
	if c := verify(token, "ward"); c.Subject != "spiffe://test.internal/coffer" {
		t.Fatal(c.Subject)
	}
	token, _, scopes, err = services.Issue(t.Context(), "coffer", "s3cret", "atoll", "b")
	if err != nil || !slices.Equal(scopes, []string{"b"}) {
		t.Fatal(err)
	}
	verify(token, "atoll")
	for _, tc := range []struct {
		id, secret, audience, scope string
		want                        error
	}{
		{"coffer", "wrong", "", "", ErrInvalidClient},
		{"nobody", "s3cret", "", "", ErrInvalidClient},
		{"coffer", "", "", "", ErrInvalidClient},
		{"coffer", "s3cret", "lark", "", ErrInvalidTarget},
		{"coffer", "s3cret", "ward", "c", ErrInvalidScope},
	} {
		if _, _, _, err := services.Issue(t.Context(), tc.id, tc.secret, tc.audience, tc.scope); !errors.Is(err, tc.want) {
			t.Error(tc, err)
		}
	}

	// ward's own tokens, signed in process and renewed at half their life.
	source := services.Source("coffer")
	if services.Source("coffer") != source {
		t.Fatal("a second source")
	}
	first, err := source.Token(t.Context())
	if err != nil || verify(first, "coffer").Subject != "spiffe://test.internal/ward" {
		t.Fatal(err)
	}
	if again, _ := source.Token(t.Context()); again != first {
		t.Fatal("renewed early")
	}
	clk.now = now.Add(3 * time.Minute)
	if later, _ := source.Token(t.Context()); later == first {
		t.Fatal("not renewed")
	}

	if _, err := NewServices("https://auth.test", keysOf(t, ring), "t", time.Minute, []ServiceAccount{{Name: "x", SecretHash: "zz"}}, clk); err == nil {
		t.Fatal("a bad hash was accepted")
	}
	if _, err := NewServices("", keysOf(t, ring), "t", time.Minute, nil, clk); err == nil {
		t.Fatal("no issuer was accepted")
	}
	var none *Services
	if none.Supported() {
		t.Fatal("nil supports")
	}
}

type movable struct{ now time.Time }

func (m *movable) Now() time.Time { return m.now }

var _ clock.Clock = (*movable)(nil)
