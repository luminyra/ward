package app

import (
	"crypto/sha256"
	"errors"
	"strings"
	"testing"
	"time"
	"uuid"
)

func TestSecretKeys(t *testing.T) {
	plain := GenerateSecretKey()
	if !strings.HasPrefix(plain, "sk_") || len(plain) != 46 || plain == GenerateSecretKey() {
		t.Fatalf("GenerateSecretKey returned %d characters", len(plain))
	}
	digest, err := DigestOf(plain)
	if err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"", "sk_", plain[3:], "pk_" + plain[3:], plain + "A", plain[:len(plain)-1] + "!"} {
		if _, err := DigestOf(bad); !errors.Is(err, ErrMalformedSecretKey) {
			t.Fatalf("DigestOf accepted %q", bad)
		}
	}

	id, appID, now := uuid.NewV7(), uuid.NewV7(), time.Now()
	k, err := NewSecretKey(id, appID, plain, now)
	if err != nil {
		t.Fatal(err)
	}
	if k.ID() != id || k.AppID() != appID || k.Digest() != digest || k.Hint() != plain[len(plain)-4:] ||
		!k.CreatedAt().Equal(now) || k.RevokedAt() != nil {
		t.Fatal("NewSecretKey did not keep its inputs")
	}
	if _, err := NewSecretKey(id, appID, "sk_nope", now); err == nil {
		t.Fatal("NewSecretKey accepted a malformed key")
	}

	later := now.Add(time.Hour)
	k.Revoke(later)
	k.Revoke(later.Add(time.Hour))
	if k.RevokedAt() == nil || !k.RevokedAt().Equal(later) {
		t.Fatal("Revoke did not keep the first revocation time")
	}
	restored := RestoreSecretKey(id, appID, digest, "abcd", now, nil, true)
	if restored.Hint() != "abcd" || restored.RevokedAt() != nil || !restored.ReadOnly() || k.ReadOnly() {
		t.Fatal("Restore did not keep its inputs")
	}
}

func TestParseSecretKeyID(t *testing.T) {
	id := uuid.NewV7()
	if got, err := ParseSecretKeyID(id.String()); err != nil || got != id {
		t.Fatalf("ParseSecretKeyID(%v) = %v, %v", id, got, err)
	}
	if _, err := ParseSecretKeyID("nope"); !errors.Is(err, ErrSecretKeyNotFound) {
		t.Fatal("a malformed key ID was accepted")
	}
}

// A key that only reads is never taken for a full one, however it is spelled
// or whatever is stored of it.
func TestReadOnlyKeys(t *testing.T) {
	plain := GenerateReadOnlyKey()
	if !strings.HasPrefix(plain, "rk_") || len(plain) != 46 || plain == GenerateReadOnlyKey() {
		t.Fatalf("GenerateReadOnlyKey returned %d characters", len(plain))
	}
	k, err := NewSecretKey(uuid.NewV7(), uuid.NewV7(), plain, time.Now())
	if err != nil || !k.ReadOnly() || k.Hint() != plain[len(plain)-4:] {
		t.Fatalf("NewSecretKey: %v", err)
	}
	if digest, err := ReadOnlyDigestOf(plain); err != nil || digest != k.Digest() {
		t.Fatalf("ReadOnlyDigestOf: %v", err)
	}
	full := "sk_" + plain[3:]
	if digest, err := DigestOf(full); err != nil || digest == k.Digest() {
		t.Fatal("the same key as a full one has its digest")
	}
	if sha256.Sum256([]byte(plain)) == k.Digest() {
		t.Fatal("the digest is one that a ward without read-only keys would make")
	}
	if _, err := DigestOf(plain); !errors.Is(err, ErrMalformedSecretKey) {
		t.Fatal("a key that only reads passed for a full one")
	}
	if _, err := ReadOnlyDigestOf(full); !errors.Is(err, ErrMalformedSecretKey) {
		t.Fatal("a full key passed for one that only reads")
	}
}
