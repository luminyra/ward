package app

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"strings"
	"time"
	"uuid"
)

// An app's backend authenticates with a secret key. Ward stores only its
// SHA-256 digest: a key has 256 bits of entropy, so a slow password hash
// adds nothing.

const secretKeyPrefix = "sk_"

// Digest is the stored form of a secret key.
type Digest [sha256.Size]byte

// GenerateSecretKey returns a new key, such as sk_q3Jx..., with 256 bits of
// entropy. The caller shows it once and never stores it.
func GenerateSecretKey() string {
	var b [32]byte
	rand.Read(b[:])
	return secretKeyPrefix + base64.RawURLEncoding.EncodeToString(b[:])
}

// DigestOf checks the format of a secret key and returns its digest.
func DigestOf(secret string) (Digest, error) {
	body, ok := strings.CutPrefix(secret, secretKeyPrefix)
	if b, err := base64.RawURLEncoding.Strict().DecodeString(body); !ok || err != nil || len(b) != 32 {
		return Digest{}, ErrMalformedSecretKey
	}
	return sha256.Sum256([]byte(secret)), nil
}

// SecretKey is an aggregate root of its own: revoking a key does not change
// its app.
type SecretKey struct {
	id        uuid.UUID
	appID     uuid.UUID
	digest    Digest
	hint      string
	createdAt time.Time
	revokedAt *time.Time
}

// ParseSecretKeyID reads a key ID as clients send it. A malformed ID names
// no key, so it reports ErrSecretKeyNotFound.
func ParseSecretKeyID(s string) (uuid.UUID, error) {
	id, err := uuid.Parse(s)
	if err != nil {
		return uuid.UUID{}, ErrSecretKeyNotFound
	}
	return id, nil
}

// NewSecretKey records a key made by GenerateSecretKey.
func NewSecretKey(id, appID uuid.UUID, secret string, now time.Time) (*SecretKey, error) {
	digest, err := DigestOf(secret)
	if err != nil {
		return nil, err
	}
	return &SecretKey{id: id, appID: appID, digest: digest, hint: secret[len(secret)-4:], createdAt: now}, nil
}

// RestoreSecretKey rebuilds a stored key without validating it. Only
// repositories call it.
func RestoreSecretKey(id, appID uuid.UUID, digest Digest, hint string, createdAt time.Time, revokedAt *time.Time) *SecretKey {
	return &SecretKey{id: id, appID: appID, digest: digest, hint: hint, createdAt: createdAt, revokedAt: revokedAt}
}

// Revoke stops the key from authenticating. Revoking twice keeps the first
// time.
func (k *SecretKey) Revoke(now time.Time) {
	if k.revokedAt == nil {
		k.revokedAt = &now
	}
}

func (k *SecretKey) ID() uuid.UUID         { return k.id }
func (k *SecretKey) AppID() uuid.UUID      { return k.appID }
func (k *SecretKey) Digest() Digest        { return k.digest }
func (k *SecretKey) Hint() string          { return k.hint }
func (k *SecretKey) CreatedAt() time.Time  { return k.createdAt }
func (k *SecretKey) RevokedAt() *time.Time { return k.revokedAt }
