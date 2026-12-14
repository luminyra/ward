package password

import (
	"context"
	"encoding/base64"
	"errors"
	"strings"
	"testing"

	"github.com/luminyra/conc"
	"golang.org/x/crypto/argon2"
	"golang.org/x/crypto/bcrypt"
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

func TestImportedHashes(t *testing.T) {
	h := NewArgon2Hasher()
	const password = "test password fixture"
	bc, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.MinCost)
	if err != nil {
		t.Fatal(err)
	}
	// Argon2id with a salt and a digest of other lengths than ward's own.
	salt, enc := []byte("eight-by"), base64.RawStdEncoding
	foreign := "$argon2id$v=19$m=8192,t=1,p=1$" + enc.EncodeToString(salt) + "$" +
		enc.EncodeToString(argon2.IDKey([]byte(password), salt, 1, 8192, 1, 24))
	for _, encoded := range []string{string(bc), "$2y$" + string(bc)[4:], foreign} {
		if !h.Supported(encoded) {
			t.Fatalf("%q is not supported", encoded)
		}
		if matched, rehash, err := h.Verify(t.Context(), password, encoded); err != nil || !matched || !rehash {
			t.Fatalf("%q: matched %v, rehash %v, %v", encoded, matched, rehash, err)
		}
		if matched, rehash, err := h.Verify(t.Context(), "incorrect test input", encoded); err != nil || matched || rehash {
			t.Fatalf("%q took a wrong password", encoded)
		}
	}
	// bcrypt looks at 72 bytes of a password.
	long := strings.Repeat("a", 72)
	bc, err = bcrypt.GenerateFromPassword([]byte(long), bcrypt.MinCost)
	if err != nil {
		t.Fatal(err)
	}
	if matched, _, err := h.Verify(t.Context(), long+"tail", string(bc)); err != nil || !matched {
		t.Fatalf("a long password: %v, %v", matched, err)
	}
	body := string(bc)[7:]
	for _, encoded := range []string{
		"", "plain text", "$2a$03$" + body, "$2a$15$" + body, "$2x$10$" + body, "$2a$10$" + body[1:], "$2a$10$" + body + "a",
		"$1$saltsalt$hashhashhashhash", "pbkdf2_sha256$1000$salt$hash",
		"$argon2i$v=19$m=8192,t=1,p=1$" + enc.EncodeToString(salt) + "$" + enc.EncodeToString(make([]byte, 32)),
		"$argon2id$v=19$m=8192,t=1,p=1$" + enc.EncodeToString(salt[:7]) + "$" + enc.EncodeToString(make([]byte, 32)),
		"$argon2id$v=19$m=8192,t=1,p=1$" + enc.EncodeToString(salt) + "$" + enc.EncodeToString(make([]byte, 15)),
		"$argon2id$v=19$m=8192,t=1,p=1$" + enc.EncodeToString(salt) + "$" + enc.EncodeToString(make([]byte, 65)),
	} {
		if h.Supported(encoded) {
			t.Errorf("%q is supported", encoded)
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
