package app

import (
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
	restored := RestoreSecretKey(id, appID, digest, "abcd", now, nil)
	if restored.Hint() != "abcd" || restored.RevokedAt() != nil {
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
