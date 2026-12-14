package jwt

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/hkdf"
	"crypto/sha256"
	"encoding/json"
	"encoding/pem"
	"strconv"

	"github.com/luminyra/seal"
)

// Keys are what ward signs with. ID tokens have keys of their own, so that an
// API that verifies access tokens with Access, which checks no token type,
// cannot take an ID token for one: it has the same issuer, audience and
// subject.
type Keys struct {
	Access *seal.KeyRing
	ID     *seal.KeyRing
}

// ParseKeys reads the signing keys as seal.ParseKeyRing does, and derives
// from each an ES256 key for ID tokens, which therefore rotates with it.
func ParseKeys(data []byte) (Keys, error) {
	access, err := seal.ParseKeyRing(data)
	if err != nil {
		return Keys{}, err
	}
	var ids *seal.KeyRing
	for block, rest := pem.Decode(data); block != nil; block, rest = pem.Decode(rest) {
		key, err := derive(block.Bytes)
		if err != nil {
			return Keys{}, err
		}
		if ids == nil {
			ids, err = seal.NewKeyRing(key)
		} else {
			err = ids.Add(key)
		}
		if err != nil {
			return Keys{}, err
		}
	}
	return Keys{Access: access, ID: ids}, nil
}

// derive makes the ID token key of a private key.
func derive(private []byte) (seal.SigningKey, error) {
	for attempt := 0; ; attempt++ {
		scalar, err := hkdf.Key(sha256.New, private, nil, "ward ID token key "+strconv.Itoa(attempt), 32)
		if err != nil {
			return seal.SigningKey{}, err
		}
		// A scalar of no key, about one in 2³², is drawn again.
		if key, err := ecdsa.ParseRawPrivateKey(elliptic.P256(), scalar); err == nil {
			return seal.SigningKey{Algorithm: "ES256", Signer: key}, nil
		}
	}
}

// PublicSet is the JWK Set of every key, for OpenID Connect clients, which
// verify ID tokens with it.
func (k Keys) PublicSet() ([]byte, error) {
	var all struct {
		Keys []json.RawMessage `json:"keys"`
	}
	for _, ring := range []*seal.KeyRing{k.Access, k.ID} {
		var set struct {
			Keys []json.RawMessage `json:"keys"`
		}
		if err := json.Unmarshal(ring.JWKS(), &set); err != nil {
			return nil, err
		}
		all.Keys = append(all.Keys, set.Keys...)
	}
	return json.Marshal(all)
}
