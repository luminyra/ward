package jwt

import (
	"errors"
	"maps"
	"strings"
	"testing"
	"time"
	"uuid"

	"github.com/luminyra/seal"
	"github.com/luminyra/ward/internal/application/machines"
	"github.com/luminyra/ward/internal/domain/machine"
	"github.com/luminyra/ward/internal/domain/session"
)

func TestMachines(t *testing.T) {
	key, _ := seal.GenerateKey("ES256")
	ring, _ := seal.NewKeyRing(key)
	clk := &movable{time.Now()}
	const issuer = "https://auth.test"
	m, err := NewMachines(issuer, issuer+"/oauth2/token", keysOf(t, ring), 15*time.Minute, clk)
	if err != nil {
		t.Fatal(err)
	}
	app, owner, org, id := uuid.NewV7(), uuid.NewV7(), uuid.NewV7(), machine.FormatID(uuid.NewV7())
	token, ttl, err := m.IssueMachine(t.Context(), machines.MachineToken{
		AppID: app, MachineID: id, Kind: "agent", KeyID: "kid", OwnerID: owner,
		Roles: []string{"member"}, OrgID: org, Scopes: []string{"a"},
	})
	if err != nil || ttl != 15*time.Minute {
		t.Fatal(err, ttl)
	}
	v, _ := seal.NewVerifier(seal.VerifierConfig{Issuer: issuer, Audience: []string{app.String()}, Keys: ring, Types: []string{seal.AccessTokenType}, Now: clk.Now})
	c, err := v.Verify(t.Context(), token)
	if err != nil || c.Subject != id || string(c.Raw[ClaimPrincipal]) != `"machine"` || string(c.Raw[ClaimOwner]) != `"`+owner.String()+`"` ||
		string(c.Raw["org_roles"]) != `[]` || c.Raw["sid"] != nil {
		t.Fatalf("claims %v, %v", c, err)
	}

	// ward reads its own machine tokens, and tells them from a user's.
	verifier := NewVerifier(issuer, keysOf(t, ring), clk)
	who, err := verifier.VerifyMachine(t.Context(), token)
	if err != nil || machine.FormatID(who.MachineID) != id || who.AppID != app || who.OrgID != org || who.KeyID != "kid" || !IsMachineToken(token) {
		t.Fatalf("machine %+v, %v", who, err)
	}
	if _, err := verifier.Verify(t.Context(), token); !errors.Is(err, session.ErrInvalidAccessToken) {
		t.Fatalf("a machine's token as a user's: %v", err)
	}
	signer, _ := seal.NewSigner(seal.SignerConfig{Issuer: issuer, Keys: ring, TTL: time.Minute, Type: seal.AccessTokenType, Now: clk.Now})
	foreign, _ := seal.GenerateKey("ES256")
	foreignRing, _ := seal.NewKeyRing(foreign)
	forger, _ := seal.NewSigner(seal.SignerConfig{Issuer: issuer, Keys: foreignRing, TTL: time.Minute, Type: seal.AccessTokenType, Now: clk.Now})
	claims := func(change map[string]any) map[string]any {
		out := map[string]any{ClaimPrincipal: "machine", "device_id": "kid"}
		maps.Copy(out, change)
		return out
	}
	for name, bad := range map[string]struct {
		signer  *seal.Signer
		subject string
		extra   map[string]any
	}{
		"a user":              {signer, uuid.NewV7().String(), claims(nil)},
		"a session":           {signer, id, claims(map[string]any{"sid": uuid.NewV7().String()})},
		"no key":              {signer, id, map[string]any{ClaimPrincipal: "machine"}},
		"another principal":   {signer, id, claims(map[string]any{ClaimPrincipal: "user"})},
		"a bad organization":  {signer, id, claims(map[string]any{"org_id": "x"})},
		"somebody else's key": {forger, id, claims(nil)},
	} {
		signed, err := bad.signer.Sign(t.Context(), seal.Token{Subject: bad.subject, Audience: []string{app.String()}, Extra: bad.extra})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := verifier.VerifyMachine(t.Context(), signed); !errors.Is(err, session.ErrInvalidAccessToken) {
			t.Errorf("%s: %v", name, err)
		}
	}
	later := NewVerifier(issuer, keysOf(t, ring), &movable{time.Now().Add(16 * time.Minute)})
	if _, err := later.VerifyMachine(t.Context(), token); !errors.Is(err, session.ErrInvalidAccessToken) {
		t.Fatalf("expired: %v", err)
	}
	for _, bad := range []string{"", "a.b", "a.!.c", "a.e30.c"} {
		if IsMachineToken(bad) {
			t.Errorf("%q passes for a machine's token", bad)
		}
	}

	// The machine's own assertions.
	public, _ := seal.GenerateKey("EdDSA")
	machineRing, _ := seal.NewKeyRing(public)
	k := &machine.Key{ID: public.ID, Algorithm: "EdDSA", Public: public.Signer.Public()}
	sign := func(issuer, subject, id string, ttl time.Duration) string {
		s, err := seal.NewSigner(seal.SignerConfig{Issuer: issuer, Keys: machineRing, TTL: ttl, MaxTTL: time.Hour, Now: clk.Now})
		if err != nil {
			t.Fatal(err)
		}
		a, err := s.Sign(t.Context(), seal.Token{Subject: subject, ID: id, Audience: []string{"https://auth.test"}})
		if err != nil {
			t.Fatal(err)
		}
		return a
	}
	good := sign(id, id, "", time.Minute)
	if sub, kid, ok := m.Peek(good); !ok || sub != id || kid != public.ID {
		t.Fatalf("peek %q %q %v", sub, kid, ok)
	}
	for _, bad := range []string{"a.b", "!.b.c", "e30.!.c", "e30.e30.c", strings.Repeat("a", 17<<10) + ".b.c"} {
		if _, _, ok := m.Peek(bad); ok {
			t.Errorf("peeked %q", bad[:min(len(bad), 20)])
		}
	}
	if a, err := m.Verify(t.Context(), good, id, k); err != nil || a.ID == "" || !a.ExpiresAt.After(clk.Now()) {
		t.Fatalf("verify %+v %v", a, err)
	}
	for name, bad := range map[string]string{
		"another subject": sign(id, "machine_other", "", time.Minute),
		"too long":        sign(id, id, "", time.Hour),
		"a long jti":      sign(id, id, strings.Repeat("j", 300), time.Minute),
		"another issuer":  sign("machine_other", id, "", time.Minute),
	} {
		if _, err := m.Verify(t.Context(), bad, id, k); !errors.Is(err, machine.ErrInvalidAssertion) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, err := m.Verify(t.Context(), good, id, &machine.Key{ID: "k", Algorithm: "none"}); err == nil {
		t.Error("an unknown algorithm verified")
	}
	if _, err := NewMachines(issuer, issuer, Keys{}, time.Minute, clk); err == nil {
		t.Error("no keys")
	}
}
