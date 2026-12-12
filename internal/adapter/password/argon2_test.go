package password

import (
	"context"
	"encoding/base64"
	"errors"
	"strings"
	"testing"

	"github.com/luminyra/conc"
)

func TestPasswordHash(t *testing.T) {
	const password = "test password fixture"
	h := NewArgon2Hasher()
	encoded, err := h.Hash(t.Context(), password)
	if err != nil || !strings.HasPrefix(encoded, "$argon2id$v=19$m=19456,t=2,p=1$") {
		t.Fatal("password hash did not use the ward Argon2id profile")
	}
	second, err := h.Hash(t.Context(), password)
	if err != nil || second == encoded {
		t.Fatal("password hashes reused a salt")
	}
	if matched, rehash, err := h.Verify(t.Context(), password, encoded); err != nil || !matched || rehash {
		t.Fatal("the current hash profile did not round trip")
	}
	if matched, rehash, err := h.Verify(t.Context(), "incorrect test input", encoded); err != nil || matched || rehash {
		t.Fatal("a wrong password did not reject cleanly")
	}
	if matched, rehash, err := h.Verify(t.Context(), password, ""); err != nil || matched || rehash {
		t.Fatal("dummy password comparison did not reject cleanly")
	}

	older := &Argon2Hasher{params: passwordParams{memory: 8_192, rounds: 1, lanes: 1}, limit: conc.NewSemaphore(1)}
	encoded, err = older.Hash(t.Context(), password)
	if err != nil {
		t.Fatal("could not produce a legacy profile")
	}
	if matched, rehash, err := h.Verify(t.Context(), password, encoded); err != nil || !matched || !rehash {
		t.Fatal("the legacy hash did not request rehashing")
	}
}

func TestInvalidPasswordHash(t *testing.T) {
	h := NewArgon2Hasher()
	enc := base64.RawStdEncoding
	validSalt := enc.EncodeToString(make([]byte, saltLength))
	validHash := enc.EncodeToString(make([]byte, hashLength))
	for _, value := range []string{
		"$bcrypt$v=19$m=19456,t=2,p=1$" + validSalt + "$" + validHash,
		"$argon2id$v=20$m=19456,t=2,p=1$" + validSalt + "$" + validHash,
		"$argon2id$v=19$m=4294967295,t=2,p=1$" + validSalt + "$" + validHash,
		"$argon2id$v=19$m=19456,t=2,p=0$" + validSalt + "$" + validHash,
		"$argon2id$v=19$m=19456,t=2,p=1tail$" + validSalt + "$" + validHash,
		"$argon2id$v=19$m=19456,t=2,p=1$$" + validHash,
		"$argon2id$v=19$m=19456,t=2,p=1$" + validSalt + "$" + strings.Repeat("@", len(validHash)),
	} {
		if _, _, err := h.Verify(t.Context(), "test input", value); !errors.Is(err, errPasswordHash) {
			t.Fatalf("malformed PHC input %q was not refused", value)
		}
	}
}

func TestPasswordWaitingHonorsContext(t *testing.T) {
	h := &Argon2Hasher{params: passwordParams{memory: 8_192, rounds: 1, lanes: 1}, limit: conc.NewSemaphore(1)}
	if err := h.limit.Acquire(t.Context(), 1); err != nil {
		t.Fatal("could not start semaphore fixture")
	}
	defer h.limit.Release(1)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := h.Hash(ctx, "test input"); !errors.Is(err, context.Canceled) {
		t.Fatal("hashing did not honor cancellation while waiting")
	}
	if _, _, err := h.Verify(ctx, "test input", ""); !errors.Is(err, context.Canceled) {
		t.Fatal("verification did not honor cancellation while waiting")
	}
}
