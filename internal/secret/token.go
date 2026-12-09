package secret

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
)

// NewRefreshToken returns an opaque session credential.
func NewRefreshToken() string { return randomCredential("wrt_", 32) }

// NewClientID returns a globally unique service account client ID.
func NewClientID() string { return randomCredential("wsa_", 16) }

// NewClientSecret returns an opaque service account credential.
func NewClientSecret() string { return randomCredential("wss_", 32) }

func randomCredential(prefix string, size int) string {
	value := make([]byte, size)
	rand.Read(value)
	return prefix + base64.RawURLEncoding.EncodeToString(value)
}

// Digest returns the SHA-256 value stored in place of an opaque credential.
func Digest(value string) [sha256.Size]byte { return sha256.Sum256([]byte(value)) }

// Matches reports whether a submitted credential has the stored digest.
func Matches(value string, stored []byte) bool {
	digest := Digest(value)
	return subtle.ConstantTimeCompare(digest[:], stored) == 1
}
