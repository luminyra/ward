package machine_test

import (
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"slices"
	"strings"
	"testing"
	"time"
	"uuid"

	"github.com/luminyra/veto"
	"github.com/luminyra/ward/internal/domain/activity"
	"github.com/luminyra/ward/internal/domain/machine"
)

// reasons returns the reasons of a veto error, by field.
func reasons(err error) map[string]string {
	v, ok := errors.AsType[*veto.Error](err)
	if !ok {
		return nil
	}
	got := map[string]string{}
	for _, violation := range v.Violations {
		got[violation.Field] = violation.Reason
	}
	return got
}

func TestIDs(t *testing.T) {
	id := uuid.NewV7()
	s := machine.FormatID(id)
	if !strings.HasPrefix(s, machine.IDPrefix) || !machine.IsID(s) {
		t.Fatalf("got %q", s)
	}
	if got, err := machine.ParseID(s); err != nil || got != id {
		t.Fatalf("got %v, %v", got, err)
	}
	for _, bad := range []string{id.String(), "machine_", "machine_x", machine.IDPrefix + strings.ToUpper(id.String()), "user_" + id.String()} {
		if _, err := machine.ParseID(bad); !errors.Is(err, machine.ErrNotFound) || machine.IsID(bad) {
			t.Errorf("%q was taken for an ID", bad)
		}
	}
}

func TestCreate(t *testing.T) {
	now := time.Now()
	org := uuid.NewV7()
	n := machine.New{ID: uuid.NewV7(), AppID: uuid.NewV7(), PoolID: uuid.NewV7(), Kind: "ai-agent", Name: " Helper ", OrgID: org,
		Grants: machine.Grants{Roles: []string{"member"}, OrgRoles: []string{"writer"}, Scopes: []string{"b", "a", "b"}}}
	m, err := machine.Create(n, now)
	if err != nil {
		t.Fatal(err)
	}
	if m.Name() != "Helper" || m.Kind() != "ai-agent" || m.OrgID() != org || m.AppID() != n.AppID || m.PoolID() != n.PoolID ||
		m.OwnerID() != (uuid.UUID{}) || m.Disabled() || !m.CreatedAt().Equal(now) || !m.UpdatedAt().Equal(now) ||
		!slices.Equal(m.Scopes, []string{"a", "b"}) || m.PublicID() != machine.FormatID(n.ID) || len(m.Keys()) != 0 {
		t.Fatalf("got %+v", m)
	}

	bad := machine.New{Kind: "Agent!", Name: "", Grants: machine.Grants{
		Roles: []string{"Bad Role"}, OrgRoles: []string{"writer"}, Scopes: []string{"has space"}}}
	_, err = machine.Create(bad, now)
	got := reasons(err)
	for field, reason := range map[string]string{"kind": "MACHINE_KIND", "organization_roles": "NO_ORGANIZATION", "scopes": "SCOPE"} {
		if got[field] != reason {
			t.Errorf("%s: got %q, want %q (%v)", field, got[field], reason, err)
		}
	}
	if got["display_name"] == "" || got["roles"] == "" {
		t.Errorf("got %v", got)
	}
	many := make([]string, 21)
	for i := range many {
		many[i] = fmt.Sprint("s", i)
	}
	if _, err := machine.Create(machine.New{Kind: "bot", Name: "Bot", Grants: machine.Grants{Scopes: many}}, now); err == nil {
		t.Error("21 scopes were accepted")
	}
}

func TestStates(t *testing.T) {
	now := time.Now()
	m, _ := machine.Create(machine.New{ID: uuid.NewV7(), Kind: "bot", Name: "Bot", Grants: machine.Grants{Scopes: []string{"read", "write"}}}, now)
	later := now.Add(time.Minute)
	m.Enable(later)
	if !m.UpdatedAt().Equal(now) {
		t.Fatal("enabling an enabled machine changed it")
	}
	m.Disable(later)
	m.Disable(later.Add(time.Minute))
	if !m.Disabled() || !m.UpdatedAt().Equal(later) {
		t.Fatalf("disabled: %v at %v", m.Disabled(), m.UpdatedAt())
	}
	m.Enable(later.Add(time.Hour))
	if m.Disabled() {
		t.Fatal("still disabled")
	}

	if got, err := m.GrantScopes(nil); err != nil || !slices.Equal(got, []string{"read", "write"}) {
		t.Fatalf("all: %v %v", got, err)
	}
	if got, err := m.GrantScopes([]string{"write", "write"}); err != nil || !slices.Equal(got, []string{"write"}) {
		t.Fatalf("some: %v %v", got, err)
	}
	if _, err := m.GrantScopes([]string{"admin"}); !errors.Is(err, machine.ErrInvalidScope) {
		t.Fatalf("more: %v", err)
	}

	k, _ := machine.NewKey(pemOf(t, ecKey(t).Public()), "", nil, now)
	r := machine.Restore(machine.New{ID: m.ID(), Kind: "bot", Name: "Bot"}, true, now, now, []*machine.Key{k})
	if r.Key(k.ID) != k || r.Key("other") != nil || !slices.Equal(r.KeyIDs(), []string{k.ID}) || !r.Disabled() || r.Name() != "Bot" {
		t.Fatalf("restored %+v", r)
	}
}

func ecKey(t *testing.T) *ecdsa.PrivateKey {
	t.Helper()
	k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return k
}

func pemOf(t *testing.T, public any) string {
	t.Helper()
	der, err := x509.MarshalPKIXPublicKey(public)
	if err != nil {
		t.Fatal(err)
	}
	return string(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der}))
}

func jwkOf(members map[string]string) string {
	data, _ := json.Marshal(members)
	return string(data)
}

func TestKeys(t *testing.T) {
	now := time.Now()
	b64 := base64.RawURLEncoding.EncodeToString
	ec := ecKey(t)
	edPublic, _, _ := ed25519.GenerateKey(rand.Reader)
	rsaKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	point, _ := ec.PublicKey.Bytes()

	for _, c := range []struct {
		name, key, alg string
	}{
		{"EC PEM", pemOf(t, ec.Public()), machine.ES256},
		{"EC JWK", jwkOf(map[string]string{"kty": "EC", "crv": "P-256", "x": b64(point[1:33]), "y": b64(point[33:]), "alg": "ES256"}), machine.ES256},
		{"Ed25519 PEM", pemOf(t, edPublic), machine.EdDSA},
		{"Ed25519 JWK", jwkOf(map[string]string{"kty": "OKP", "crv": "Ed25519", "x": b64(edPublic)}), machine.EdDSA},
		{"RSA PEM", pemOf(t, &rsaKey.PublicKey), machine.RS256},
		{"RSA JWK", jwkOf(map[string]string{"kty": "RSA", "n": b64(rsaKey.N.Bytes()), "e": b64(big.NewInt(int64(rsaKey.E)).Bytes())}), machine.RS256},
	} {
		k, err := machine.NewKey(c.key, " laptop ", nil, now)
		if err != nil || k.Algorithm != c.alg || k.Name != "laptop" || k.ID != machine.Thumbprint(k.Public) || !k.Usable(now.Add(time.Hour)) {
			t.Errorf("%s: %+v, %v", c.name, k, err)
			continue
		}
		der, err := k.DER()
		if err != nil {
			t.Fatal(err)
		}
		restored, err := machine.RestoreKey(k.ID, der, k.Name, now, nil, nil)
		if err != nil || restored.Algorithm != c.alg || machine.Thumbprint(restored.Public) != k.ID {
			t.Errorf("%s restored: %+v, %v", c.name, restored, err)
		}
	}

	// The RFC 7638 example, section 3.1.
	rfc := jwkOf(map[string]string{"kty": "RSA", "e": "AQAB", "n": "0vx7agoebGcQSuuPiLJXZptN9nndrQmbXEps2aiAFbWhM78LhWx4cbbfAAtVT86zwu1RK7aPFFxuhDR1L6tSoc_BJECPebWKRXjBZCiFV4n3oknjhMstn64tZ_2W-5JsGY4Hc5n9yBXArwl93lqt7_RN5w6Cf0h4QyQ5v-65YGjQR0_FDW2QvzqY368QQMicAtaSqzs8KJZgnYb9c7d0zgdAZHzu6qMQvRL5hajrn1n91CbOpbISD08qNLyrdkt-bFTWhAI4vMQFh6WeZu0fM4lFd2NcRwr3XPksINHaQ-G_xBniIqbw0Ls1jF44-csFCur-kEgU8awapJzKnqDKgw"})
	if k, err := machine.NewKey(rfc, "", nil, now); err != nil || k.ID != "NzbLsXh8uDCcd-6MNwXF4W_7noWXFZAfHkxZsRGC9Xs" {
		t.Fatalf("RFC 7638: %+v, %v", k, err)
	}

	past, future := now.Add(-time.Second), now.Add(time.Hour)
	if k, err := machine.NewKey(pemOf(t, ec.Public()), "", &future, now); err != nil || !k.Usable(now) || k.Usable(future) {
		t.Fatalf("expiring: %+v, %v", k, err)
	}
	if got := reasons(func() error { _, err := machine.NewKey(pemOf(t, ec.Public()), "", &past, now); return err }()); got["expire_time"] != "PAST" {
		t.Fatalf("past: %v", got)
	}
	if _, err := machine.NewKey(pemOf(t, ec.Public()), strings.Repeat("n", 101), nil, now); err == nil {
		t.Fatal("a long name was accepted")
	}

	small, _ := rsa.GenerateKey(rand.Reader, 1024)
	p384, _ := ecdsa.GenerateKey(elliptic.P384(), rand.Reader)
	privateDER, _ := x509.MarshalPKCS8PrivateKey(ec)
	for name, key := range map[string]string{
		"empty":         "",
		"text":          "not a key",
		"private PEM":   string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: privateDER})),
		"bad DER":       string(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: []byte{1, 2}})),
		"trailing":      pemOf(t, ec.Public()) + "more",
		"small RSA":     pemOf(t, &small.PublicKey),
		"P-384":         pemOf(t, p384.Public()),
		"private JWK":   jwkOf(map[string]string{"kty": "EC", "crv": "P-256", "x": b64(point[1:33]), "y": b64(point[33:]), "d": "secret"}),
		"bad JSON":      "{",
		"bad EC":        jwkOf(map[string]string{"kty": "EC", "crv": "P-256", "x": "AA", "y": "AA"}),
		"off the curve": jwkOf(map[string]string{"kty": "EC", "crv": "P-256", "x": b64(make([]byte, 32)), "y": b64(make([]byte, 32))}),
		"bad OKP":       jwkOf(map[string]string{"kty": "OKP", "crv": "X25519", "x": b64(edPublic)}),
		"bad RSA":       jwkOf(map[string]string{"kty": "RSA", "n": "!", "e": "AQAB"}),
		"wrong alg":     jwkOf(map[string]string{"kty": "OKP", "crv": "Ed25519", "x": b64(edPublic), "alg": "ES256"}),
		"symmetric":     jwkOf(map[string]string{"kty": "oct", "k": "AA"}),
	} {
		if _, err := machine.NewKey(key, "", nil, now); err == nil {
			t.Errorf("%s was accepted", name)
		} else if got := reasons(err)["public_key"]; got == "" {
			t.Errorf("%s: %v", name, err)
		}
	}

	if _, err := machine.RestoreKey("id", []byte{1}, "", now, nil, nil); err == nil {
		t.Fatal("bad DER restored")
	}
	smallDER, _ := x509.MarshalPKIXPublicKey(&small.PublicKey)
	if _, err := machine.RestoreKey("id", smallDER, "", now, nil, nil); err == nil {
		t.Fatal("a small key restored")
	}
}

func TestEnrollmentCodes(t *testing.T) {
	now := time.Now()
	a, b := machine.NewEnrollmentCode(now, time.Hour), machine.NewEnrollmentCode(now, time.Hour)
	if a.Code == b.Code || !strings.HasPrefix(a.Code, machine.EnrollmentPrefix) || !a.ExpiresAt.Equal(now.Add(time.Hour)) {
		t.Fatalf("got %+v and %+v", a, b)
	}
	da, ok := machine.EnrollmentDigest(a.Code)
	db, _ := machine.EnrollmentDigest(b.Code)
	if !ok || da == db {
		t.Fatal("digests")
	}
	for _, bad := range []string{"", a.Code[len(machine.EnrollmentPrefix):], a.Code + "x", "enroll_short"} {
		if _, ok := machine.EnrollmentDigest(bad); ok {
			t.Errorf("%q was taken for a code", bad)
		}
	}
}

func TestEvents(t *testing.T) {
	ctx := activity.WithClient(t.Context(), activity.Client{IP: "203.0.113.1"})
	id, now := uuid.NewV7(), time.Now()
	e := machine.NewEvent(ctx, id, machine.Disabled, now)
	if e.MachineID != id || e.Kind != machine.Disabled || !e.At.Equal(now) || e.Client.IP != "203.0.113.1" || e.ID == (uuid.UUID{}) {
		t.Fatalf("got %+v", e)
	}
}
