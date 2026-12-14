// Package secretbox encrypts the secrets ward must be able to read back,
// such as those of authenticator apps, so that the database alone does not
// give them away.
package secretbox

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
)

// keyBytes selects AES-256.
const keyBytes = 32

// idBytes is how much of a key's SHA-256 names it at the start of what it
// sealed.
const idBytes = 4

var errSealed = errors.New("secretbox: cannot open what was sealed")

// Box seals with AES-256-GCM. It seals with its first key and opens with any
// of them, so that keys can be rotated.
type Box struct {
	ids   []string
	aeads []cipher.AEAD
}

// New builds a box of keys, each 32 bytes in standard base64, one per line
// or separated by spaces. With none it returns nil.
func New(keys string) (*Box, error) {
	b := &Box{}
	for i, text := range strings.Fields(keys) {
		key, err := base64.StdEncoding.DecodeString(text)
		if err != nil || len(key) != keyBytes {
			return nil, fmt.Errorf("secretbox: key %d must be 32 bytes in base64, as openssl rand -base64 32 makes", i+1)
		}
		block, err := aes.NewCipher(key)
		if err != nil {
			return nil, err
		}
		aead, err := cipher.NewGCMWithRandomNonce(block)
		if err != nil {
			return nil, err
		}
		sum := sha256.Sum256(key)
		b.ids = append(b.ids, string(sum[:idBytes]))
		b.aeads = append(b.aeads, aead)
	}
	if len(b.aeads) == 0 {
		return nil, nil
	}
	return b, nil
}

// Seal encrypts plain, bound to the owner: what is sealed for one owner does
// not open for another.
func (b *Box) Seal(plain, owner []byte) []byte {
	// The nil nonce is what NewGCMWithRandomNonce takes: it draws its own.
	return b.aeads[0].Seal([]byte(b.ids[0]), nil, plain, owner) //nolint:gosec
}

// Open decrypts what Seal made for the owner.
func (b *Box) Open(sealed, owner []byte) ([]byte, error) {
	if len(sealed) < idBytes {
		return nil, errSealed
	}
	for i, id := range b.ids {
		if id == string(sealed[:idBytes]) {
			plain, err := b.aeads[i].Open(nil, nil, sealed[idBytes:], owner)
			if err != nil {
				return nil, errSealed
			}
			return plain, nil
		}
	}
	return nil, errSealed
}
