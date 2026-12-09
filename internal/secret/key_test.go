package secret

import (
	"bytes"
	"testing"
)

func TestKeyCipher(t *testing.T) {
	current := bytes.Repeat([]byte{1}, 32)
	old := bytes.Repeat([]byte{2}, 32)
	c, err := NewKeyCipher(current, old)
	if err != nil {
		t.Fatal("valid key encryption keys were rejected")
	}
	plaintext := []byte("private key fixture")
	kid := "key-one"
	sealed := c.Seal(kid, plaintext)
	if sealed[0] != keyVersion || sealed[1] != currentKey || bytes.Contains(sealed, plaintext) ||
		bytes.Equal(sealed, c.Seal(kid, plaintext)) {
		t.Fatal("envelope format, confidentiality, or random nonce was incorrect")
	}
	data, previous, err := c.Open(kid, sealed)
	if err != nil || previous || !bytes.Equal(data, plaintext) {
		t.Fatal("ciphertext under the current key did not round trip")
	}
	if _, _, err := c.Open("key-two", sealed); err == nil {
		t.Fatal("moving the encrypted key to another row was not detected")
	}

	older, err := NewKeyCipher(old, nil)
	if err != nil {
		t.Fatal("a single configured key was rejected")
	}
	sealed = older.Seal(kid, plaintext)
	sealed[1] = priorKey
	data, previous, err = c.Open(kid, sealed)
	if err != nil || !previous || !bytes.Equal(data, plaintext) {
		t.Fatal("ciphertext under the previous slot did not round trip")
	}
	if _, _, err := older.Open(kid, sealed); err == nil {
		t.Fatal("ciphertext requested an unconfigured slot without failing")
	}

	sealed[len(sealed)-1] ^= 1
	if _, _, err := c.Open(kid, sealed); err == nil {
		t.Fatal("tampered ciphertext was accepted")
	}
	for _, envelope := range [][]byte{nil, {2, currentKey}, {1, 2}, {2, 0, 1, 3}} {
		if _, _, err := c.Open(kid, envelope); err == nil {
			t.Fatal("malformed ciphertext was accepted")
		}
	}
	for _, keys := range [][2][]byte{{nil, nil}, {current, old[:16]}} {
		if _, err := NewKeyCipher(keys[0], keys[1]); err == nil {
			t.Fatal("invalid key size was accepted")
		}
	}
	for _, header := range [][]byte{{2, currentKey}, {keyVersion, 2}} {
		copy(sealed, header)
		if _, _, err := c.Open(kid, sealed); err == nil {
			t.Fatal("valid-length ciphertext with invalid metadata was accepted")
		}
	}
}
