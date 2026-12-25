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
//
// A key either may do all that a backend may, or only reads. Which it is, is
// part of the key: its prefix, and the way its digest is made. The digest of a
// key that reads is that of no full key, so nothing that is stored, and no code
// that knows full keys alone, such as the token endpoint or an older ward on the
// same database, can take it for one.

const secretKeyPrefix = "sk_"

// ReadOnlyKeyPrefix begins a key that only reads.
const ReadOnlyKeyPrefix = "rk_"

// readOnlyDomain goes before a key that only reads in what is hashed.
const readOnlyDomain = "ward read-only key\x00"

// Digest is the stored form of a secret key.
type Digest [sha256.Size]byte

// GenerateSecretKey returns a new key, such as sk_q3Jx..., with 256 bits of
// entropy. The caller shows it once and never stores it.
func GenerateSecretKey() string { return generateKey(secretKeyPrefix) }

// GenerateReadOnlyKey is GenerateSecretKey for a key that only reads, such as
// rk_q3Jx....
func GenerateReadOnlyKey() string { return generateKey(ReadOnlyKeyPrefix) }

func generateKey(prefix string) string {
	var b [32]byte
	rand.Read(b[:])
	return prefix + base64.RawURLEncoding.EncodeToString(b[:])
}

// DigestOf checks the format of a full secret key and returns its digest. A
// key that only reads is malformed to it: see ReadOnlyDigestOf.
func DigestOf(secret string) (Digest, error) { return digestOf(secret, secretKeyPrefix, "") }

// ReadOnlyDigestOf is DigestOf for a key that only reads, and takes no other.
func ReadOnlyDigestOf(secret string) (Digest, error) {
	return digestOf(secret, ReadOnlyKeyPrefix, readOnlyDomain)
}

func digestOf(secret, prefix, domain string) (Digest, error) {
	body, ok := strings.CutPrefix(secret, prefix)
	if b, err := base64.RawURLEncoding.Strict().DecodeString(body); !ok || err != nil || len(b) != 32 {
		return Digest{}, ErrMalformedSecretKey
	}
	return sha256.Sum256([]byte(domain + secret)), nil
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
	readOnly  bool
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

// NewSecretKey records a key made by GenerateSecretKey or GenerateReadOnlyKey,
// which stays what it is.
func NewSecretKey(id, appID uuid.UUID, secret string, now time.Time) (*SecretKey, error) {
	readOnly := strings.HasPrefix(secret, ReadOnlyKeyPrefix)
	read := DigestOf
	if readOnly {
		read = ReadOnlyDigestOf
	}
	digest, err := read(secret)
	if err != nil {
		return nil, err
	}
	return &SecretKey{id: id, appID: appID, digest: digest, hint: secret[len(secret)-4:], createdAt: now, readOnly: readOnly}, nil
}

// RestoreSecretKey rebuilds a stored key without validating it. Only
// repositories call it.
func RestoreSecretKey(id, appID uuid.UUID, digest Digest, hint string, createdAt time.Time, revokedAt *time.Time, readOnly bool) *SecretKey {
	return &SecretKey{id: id, appID: appID, digest: digest, hint: hint, createdAt: createdAt, revokedAt: revokedAt, readOnly: readOnly}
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

// ReadOnly reports whether the key only reads.
func (k *SecretKey) ReadOnly() bool { return k.readOnly }
