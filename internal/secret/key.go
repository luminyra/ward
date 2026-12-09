package secret

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"errors"
)

const (
	keyVersion = 1
	currentKey = 0
	priorKey   = 1
	headerSize = 2
	nonceSize  = 12
)

var errEncryptedKey = errors.New("ward: invalid encrypted signing key")

// KeyCipher protects signing keys with AES-256-GCM under the current and
// optional previous key encryption keys.
type KeyCipher struct {
	keys [2]cipher.AEAD
}

// NewKeyCipher constructs a cipher from the current and, if supplied, previous
// 32-byte key encryption keys.
func NewKeyCipher(current, previous []byte) (*KeyCipher, error) {
	if len(current) != 32 || len(previous) != 0 && len(previous) != 32 {
		return nil, errors.New("ward: key encryption keys must be 32 bytes")
	}
	var c KeyCipher
	for slot, key := range [][]byte{current, previous} {
		if len(key) == 0 {
			continue
		}
		block, err := aes.NewCipher(key)
		if err != nil {
			return nil, errEncryptedKey
		}
		c.keys[slot], err = cipher.NewGCM(block)
		if err != nil {
			return nil, errEncryptedKey
		}
	}
	return &c, nil
}

// Seal binds plaintext to kid and encrypts it with the current key.
func (c *KeyCipher) Seal(kid string, plaintext []byte) []byte {
	out := make([]byte, headerSize+nonceSize)
	out[0] = keyVersion
	out[1] = currentKey
	nonce := out[headerSize:]
	rand.Read(nonce)
	return c.keys[currentKey].Seal(out, nonce, plaintext, keyAAD(kid))
}

// Open verifies and decrypts the envelope for kid. The second result indicates
// that the envelope was encrypted under the previous key.
func (c *KeyCipher) Open(kid string, envelope []byte) (plaintext []byte, previous bool, err error) {
	if len(envelope) < headerSize+nonceSize || envelope[0] != keyVersion || envelope[1] > priorKey {
		return nil, false, errEncryptedKey
	}
	slot := envelope[1]
	key := c.keys[slot]
	if key == nil {
		return nil, false, errEncryptedKey
	}
	split := headerSize + nonceSize
	plaintext, err = key.Open(nil, envelope[headerSize:split], envelope[split:], keyAAD(kid))
	if err != nil {
		return nil, false, errEncryptedKey
	}
	return plaintext, slot == priorKey, nil
}

func keyAAD(kid string) []byte { return []byte("signing_keys:" + kid) }
