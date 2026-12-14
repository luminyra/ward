package jwt

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"slices"
	"testing"
)

func TestParseKeys(t *testing.T) {
	privateKey := func() []byte {
		key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		if err != nil {
			t.Fatal(err)
		}
		der, err := x509.MarshalPKCS8PrivateKey(key)
		if err != nil {
			t.Fatal(err)
		}
		return pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})
	}
	kids := func(set []byte) []string {
		var parsed struct {
			Keys []struct {
				ID string `json:"kid"`
			} `json:"keys"`
		}
		if err := json.Unmarshal(set, &parsed); err != nil {
			t.Fatal(err)
		}
		found := make([]string, len(parsed.Keys))
		for i, k := range parsed.Keys {
			found[i] = k.ID
		}
		slices.Sort(found)
		return found
	}
	first, second := privateKey(), privateKey()
	keys, err := ParseKeys(slices.Concat(first, second))
	if err != nil {
		t.Fatal(err)
	}
	public, err := keys.PublicSet()
	if err != nil {
		t.Fatal(err)
	}
	access, ids := kids(keys.Access.JWKS()), kids(keys.ID.JWKS())
	if len(access) != 2 || len(ids) != 2 || len(kids(public)) != 4 || slices.ContainsFunc(ids, func(id string) bool { return slices.Contains(access, id) }) {
		t.Fatalf("access %v, ID %v", access, ids)
	}
	// Every instance derives the same, and the first signs.
	again, err := ParseKeys(first)
	if err != nil {
		t.Fatal(err)
	}
	if again.ID.Active() != keys.ID.Active() || again.Access.Active() != keys.Access.Active() {
		t.Error("the ID key changed")
	}
	if _, err := ParseKeys([]byte("nonsense")); err == nil {
		t.Error("nonsense was accepted")
	}
}
