// Package token signs access tokens with seal and publishes the keys that
// verify them.
package token

import (
	"crypto"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rsa"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"

	"github.com/luminyra/seal"
)

// ParseKeys reads PEM-encoded PKCS #8 private keys: P-256 for ES256,
// Ed25519 for EdDSA, or RSA of at least 2048 bits for RS256. The first key
// signs; the others only appear in the JWKS, so that tokens they signed
// verify until they expire. Rotate by putting a new key first and removing
// the old one after the access token lifetime.
func ParseKeys(pemData string) (*seal.KeyRing, error) {
	var keys []seal.SigningKey
	rest := []byte(pemData)
	for {
		var block *pem.Block
		block, rest = pem.Decode(rest)
		if block == nil {
			break
		}
		if block.Type != "PRIVATE KEY" {
			return nil, fmt.Errorf("token: PEM block %d is %q, want PRIVATE KEY (PKCS #8)", len(keys)+1, block.Type)
		}
		parsed, err := x509.ParsePKCS8PrivateKey(block.Bytes)
		if err != nil {
			return nil, fmt.Errorf("token: key %d: %w", len(keys)+1, err)
		}
		key, err := signingKey(parsed)
		if err != nil {
			return nil, fmt.Errorf("token: key %d: %w", len(keys)+1, err)
		}
		keys = append(keys, key)
	}
	if len(keys) == 0 {
		return nil, errors.New("token: no PEM private key found")
	}
	ring, err := seal.NewKeyRing(keys[0])
	if err != nil {
		return nil, err
	}
	for _, k := range keys[1:] {
		if err := ring.Add(k); err != nil {
			return nil, err
		}
	}
	return ring, nil
}

func signingKey(key any) (seal.SigningKey, error) {
	switch k := key.(type) {
	case *ecdsa.PrivateKey:
		if k.Curve != elliptic.P256() {
			return seal.SigningKey{}, errors.New("ECDSA keys must use P-256")
		}
		return seal.SigningKey{Algorithm: "ES256", Signer: k}, nil
	case ed25519.PrivateKey:
		return seal.SigningKey{Algorithm: "EdDSA", Signer: k}, nil
	case *rsa.PrivateKey:
		if k.N.BitLen() < 2048 {
			return seal.SigningKey{}, errors.New("RSA keys must have at least 2048 bits")
		}
		return seal.SigningKey{Algorithm: "RS256", Signer: crypto.Signer(k)}, nil
	}
	return seal.SigningKey{}, fmt.Errorf("unsupported key type %T", key)
}
