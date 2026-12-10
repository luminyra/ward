package keys

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"net/http/httptest"
	"slices"
	"testing"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/luminyra/cask"
	"github.com/luminyra/seal"
	"github.com/luminyra/ward/internal/secret"
	"github.com/luminyra/ward/internal/store"
)

func testCipher(t *testing.T) *secret.KeyCipher {
	t.Helper()
	cipher, err := secret.NewKeyCipher(bytes.Repeat([]byte{1}, 32), bytes.Repeat([]byte{2}, 32))
	if err != nil {
		t.Fatal("cannot configure fixture key cipher")
	}
	return cipher
}

func TestSelectKeys(t *testing.T) {
	rotation := time.Date(2030, time.January, 1, 0, 0, 0, 0, time.UTC)
	end := rotation.Add(3 * time.Hour)
	rows := []store.SigningKey{
		{KID: "new", NotBefore: rotation.Add(2 * time.Hour)},
		{KID: "old", NotBefore: rotation.Add(-rotationAge), NotAfter: &end},
	}
	for _, step := range []struct {
		name    string
		offset  time.Duration
		public  []string
		signing string
	}{
		{"before rotation", -time.Second, []string{"old"}, "old"},
		{"publication", 0, []string{"new", "old"}, "old"},
		{"before activation", 2*time.Hour - time.Nanosecond, []string{"new", "old"}, "old"},
		{"activation", 2 * time.Hour, []string{"new", "old"}, "new"},
		{"before removal", 3*time.Hour - time.Nanosecond, []string{"new", "old"}, "new"},
		{"removal", 3 * time.Hour, []string{"new"}, "new"},
		{"next rotation", rotationAge, []string{"new"}, "new"},
	} {
		t.Run(step.name, func(t *testing.T) {
			visible := rows
			if step.offset < 0 {
				visible = visible[1:]
			}
			published, active := selectKeys(visible, rotation.Add(step.offset))
			ids := make([]string, 0, len(published))
			for _, key := range published {
				ids = append(ids, key.KID)
			}
			if !slices.Equal(ids, step.public) || active != step.signing {
				t.Fatal("key schedule differs from the expected timeline")
			}
		})
	}
}

func TestPublishedRing(t *testing.T) {
	now := time.Date(2030, time.January, 1, 0, 0, 0, 0, time.UTC)
	m := New(nil, testCipher(t), "EdDSA", func() time.Time { return now })
	if !errors.Is(m.syncRing(nil, now), errNoSigningKey) || m.Ring() != nil {
		t.Fatal("an empty installation must not publish a signing ring")
	}
	old, err := m.generate(now.Add(-rotationAge))
	if err != nil {
		t.Fatal("cannot generate the old key")
	}
	m.algorithm = "ES256"
	next, err := m.generate(now.Add(publishLead))
	if err != nil {
		t.Fatal("cannot generate the successor")
	}
	end := now.Add(publishTail)
	old.NotAfter = &end

	if err := m.syncRing([]store.SigningKey{old}, now); err != nil {
		t.Fatal("cannot initialize the key ring")
	}
	if err := m.syncRing([]store.SigningKey{old, next}, now); err != nil {
		t.Fatal("cannot publish the successor")
	}
	ring := m.Ring()
	server := httptest.NewServer(ring.Handler(5 * time.Minute))
	defer server.Close()
	remote := seal.JWKS(server.URL, seal.JWKSConfig{TTL: time.Hour, Client: server.Client()})
	if _, err := remote.Key(t.Context(), next.KID, next.Algorithm); err != nil {
		t.Fatal("the future key must be published before activation")
	}

	signer, err := seal.NewSigner(seal.SignerConfig{Issuer: server.URL, Keys: ring, Now: func() time.Time { return now }})
	if err != nil {
		t.Fatal("cannot initialize the signer")
	}
	verifier, err := seal.NewVerifier(seal.VerifierConfig{
		Issuer: server.URL, Audience: []string{"api"}, Keys: remote,
		Now: func() time.Time { return now },
	})
	if err != nil {
		t.Fatal("cannot initialize the external verifier")
	}
	issue := func(expected string) string {
		t.Helper()
		value, err := signer.Sign(t.Context(), seal.Token{Subject: "fixture", Audience: []string{"api"}})
		if err != nil || ring.Active() != expected {
			t.Fatal("the expected key did not sign the access token")
		}
		return value
	}
	verify := func(value string) {
		t.Helper()
		if _, err := verifier.Verify(t.Context(), value); err != nil {
			t.Fatal("the external verifier rejected an unexpired token")
		}
	}
	oldToken := issue(old.KID)
	verify(oldToken)
	now = next.NotBefore.Add(-time.Second)
	lastOldToken := issue(old.KID)
	now = next.NotBefore
	if err := m.syncRing([]store.SigningKey{old, next}, now); err != nil {
		t.Fatal("cannot activate the successor")
	}
	verify(lastOldToken)
	verify(issue(next.KID))
	now = end
	if err := m.syncRing([]store.SigningKey{old, next}, now); err != nil {
		t.Fatal("cannot remove the retired key")
	}
	if _, err := ring.Key(t.Context(), old.KID, old.Algorithm); err == nil {
		t.Fatal("retired key was still published")
	}
	invalid := next
	invalid.KID = "unreadable"
	if !errors.Is(m.syncRing([]store.SigningKey{invalid}, now), errKeyMaterial) || ring.Active() != next.KID {
		t.Fatal("invalid key material must preserve the active ring")
	}
}

func TestReencryptPreviousKey(t *testing.T) {
	m := New(nil, testCipher(t), "EdDSA", nil)
	row, err := m.generate(m.now())
	if err != nil {
		t.Fatal("cannot generate signing key fixture")
	}
	previous, err := secret.NewKeyCipher(bytes.Repeat([]byte{2}, 32), nil)
	if err != nil {
		t.Fatal("cannot configure previous test cipher")
	}
	decoded, _, err := m.cipher.Open(row.KID, row.PrivateEnc)
	if err != nil {
		t.Fatal("cannot decrypt fixture")
	}
	defer clear(decoded)
	row.PrivateEnc = previous.Seal(row.KID, decoded)
	row.PrivateEnc[1] = 1
	if err := m.reencrypt(&row); err != nil {
		t.Fatal("cannot reencrypt previous fixture")
	}
	encoded, wasPrevious, err := m.cipher.Open(row.KID, row.PrivateEnc)
	if err != nil || wasPrevious || !bytes.Equal(decoded, encoded) {
		t.Fatal("reencrypted key changed its material")
	}
	clear(encoded)
	row.PrivateEnc = nil
	if !errors.Is(m.reencrypt(&row), errKeyMaterial) {
		t.Fatal("cleanup accepted an invalid envelope")
	}
}

func TestCanceledKeyOperations(t *testing.T) {
	pool, err := sql.Open("pgx", "postgres://localhost/ward?sslmode=disable")
	if err != nil {
		t.Fatal("cannot open database handle")
	}
	defer pool.Close()
	db, err := cask.New(pool, cask.Config{Dialect: cask.Postgres})
	if err != nil {
		t.Fatal("cannot configure key store")
	}
	s := store.New(db)
	m := New(s, testCipher(t), "EdDSA", nil)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	record := func(context.Context, string) error { return nil }
	cluster, local := m.Schedulers(nil, time.Minute, time.Hour, record)
	if cluster.Claimer != s || local.Claimer != nil || cluster.Location != time.UTC {
		t.Fatal("schedulers do not implement the cluster and local policies")
	}
	if m.Bootstrap(ctx) == nil || m.Reload(ctx) == nil || m.Rotate(ctx, record) == nil || m.cleanup(ctx, time.Minute, time.Hour) == nil {
		t.Fatal("key operations ignored database cancellation")
	}
}
