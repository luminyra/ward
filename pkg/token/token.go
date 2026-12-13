// Package token makes opaque bearer tokens that are stored only as a
// digest. A token has 256 random bits, so a fast hash is enough: there is
// nothing to guess.
package token

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
)

// Digest is the SHA-256 of a token, the only form that is stored.
type Digest [sha256.Size]byte

// New returns a random token, 43 URL-safe characters, and its digest.
func New() (string, Digest) {
	var b [32]byte
	rand.Read(b[:])
	t := base64.RawURLEncoding.EncodeToString(b[:])
	return t, Hash(t)
}

// Hash returns the digest of t.
func Hash(t string) Digest { return sha256.Sum256([]byte(t)) }
