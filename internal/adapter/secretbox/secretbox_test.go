package secretbox_test

import (
	"bytes"
	"encoding/base64"
	"testing"

	"github.com/luminyra/ward/internal/adapter/secretbox"
)

func key(b byte) string { return base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{b}, 32)) }

func TestBox(t *testing.T) {
	old, err := secretbox.New(key(1))
	if err != nil {
		t.Fatal(err)
	}
	secret, ada, bob := []byte("shared secret"), []byte("ada"), []byte("bob")
	sealed := old.Seal(secret, ada)
	if bytes.Contains(sealed, secret) || bytes.Equal(sealed, old.Seal(secret, ada)) {
		t.Fatal("not encrypted afresh")
	}

	// A new first key seals, and the old one still opens.
	rotated, err := secretbox.New(key(2) + "\n" + key(1))
	if err != nil {
		t.Fatal(err)
	}
	if got, err := rotated.Open(sealed, ada); err != nil || !bytes.Equal(got, secret) {
		t.Fatalf("opened %q, %v", got, err)
	}
	if _, err := old.Open(rotated.Seal(secret, ada), ada); err == nil {
		t.Error("the old key opened what the new one sealed")
	}

	broken := bytes.Clone(sealed)
	broken[len(broken)-1] ^= 1
	for name, input := range map[string]struct{ sealed, owner []byte }{
		"another owner": {sealed, bob}, "altered": {broken, ada}, "cut short": {sealed[:3], ada}, "no key": {[]byte("nonsense"), ada},
	} {
		if _, err := rotated.Open(input.sealed, input.owner); err == nil {
			t.Errorf("%s: opened", name)
		}
	}
}

func TestNew(t *testing.T) {
	if b, err := secretbox.New(" \n"); b != nil || err != nil {
		t.Fatalf("no keys: %v, %v", b, err)
	}
	for _, bad := range []string{"nonsense!", base64.StdEncoding.EncodeToString([]byte("short")), key(1) + " x"} {
		if _, err := secretbox.New(bad); err == nil {
			t.Errorf("%q was accepted", bad)
		}
	}
}
