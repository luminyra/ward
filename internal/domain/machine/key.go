package machine

import (
	"crypto"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"math/big"
	"strings"
	"time"

	"github.com/luminyra/veto"
)

// The algorithms of machine keys, as JWS names them.
const (
	ES256 = "ES256"
	EdDSA = "EdDSA"
	RS256 = "RS256"
)

// Key is a public key that a machine signs its assertions with. Its ID is
// the RFC 7638 JWK thumbprint of the key, which the machine names as the
// kid of its assertions and can work out by itself.
type Key struct {
	ID        string
	Algorithm string
	Public    crypto.PublicKey
	Name      string
	CreatedAt time.Time
	// ExpiresAt is nil for a key that does not expire, and LastUsedAt before
	// the key first got a token.
	ExpiresAt  *time.Time
	LastUsedAt *time.Time
}

// NewKey reads a public key, given as a PEM PUBLIC KEY block or as a JWK in
// JSON, of a P-256, Ed25519 or RSA key of 2048 to 4096 bits. name is up to
// 100 printable characters, and expiresAt, unless nil, must be after now.
func NewKey(publicKey, name string, expiresAt *time.Time, now time.Time) (*Key, error) {
	public, alg, keyErr := parsePublicKey(strings.TrimSpace(publicKey))
	name = strings.TrimSpace(name)
	err := veto.All(
		veto.Field("public_key", publicKey, veto.Required, func(string) error {
			if keyErr != nil {
				return veto.Fail("PUBLIC_KEY", "must be a PEM PUBLIC KEY or a JWK of a P-256, Ed25519 or RSA key of 2048 to 4096 bits")
			}
			return nil
		}),
		veto.Field("name", name, veto.MaxRunes(maxName), veto.Printable),
		veto.Field("expire_time", expiresAt, func(t *time.Time) error {
			if t != nil && !t.After(now) {
				return veto.Fail("PAST", "must be in the future")
			}
			return nil
		}),
	)
	if err != nil {
		return nil, err
	}
	return &Key{ID: Thumbprint(public), Algorithm: alg, Public: public, Name: name, CreatedAt: now, ExpiresAt: expiresAt}, nil
}

// RestoreKey rebuilds a stored key from the DER of its public key. Only
// repositories call it.
func RestoreKey(id string, der []byte, name string, createdAt time.Time, expiresAt, lastUsedAt *time.Time) (*Key, error) {
	public, err := x509.ParsePKIXPublicKey(der)
	if err != nil {
		return nil, err
	}
	alg, ok := algorithmOf(public)
	if !ok {
		return nil, errUnsupportedKey
	}
	return &Key{ID: id, Algorithm: alg, Public: public, Name: name, CreatedAt: createdAt, ExpiresAt: expiresAt, LastUsedAt: lastUsedAt}, nil
}

// DER returns the public key as PKIX DER, as it is stored.
func (k *Key) DER() ([]byte, error) { return x509.MarshalPKIXPublicKey(k.Public) }

// Usable reports whether the key signs at now.
func (k *Key) Usable(now time.Time) bool { return k.ExpiresAt == nil || now.Before(*k.ExpiresAt) }

// errUnsupportedKey is a key that machines may not sign with.
var errUnsupportedKey = errors.New("machine: unsupported public key")

func parsePublicKey(s string) (crypto.PublicKey, string, error) {
	var public crypto.PublicKey
	if strings.HasPrefix(s, "{") {
		var err error
		if public, err = parseJWK(s); err != nil {
			return nil, "", err
		}
	} else {
		block, rest := pem.Decode([]byte(s))
		if block == nil || block.Type != "PUBLIC KEY" || strings.TrimSpace(string(rest)) != "" {
			return nil, "", errUnsupportedKey
		}
		var err error
		if public, err = x509.ParsePKIXPublicKey(block.Bytes); err != nil {
			return nil, "", errUnsupportedKey
		}
	}
	alg, ok := algorithmOf(public)
	if !ok {
		return nil, "", errUnsupportedKey
	}
	return public, alg, nil
}

// algorithmOf returns the algorithm of a key that machines may sign with.
func algorithmOf(public crypto.PublicKey) (string, bool) {
	switch k := public.(type) {
	case *ecdsa.PublicKey:
		return ES256, k.Curve == elliptic.P256()
	case ed25519.PublicKey:
		return EdDSA, len(k) == ed25519.PublicKeySize
	case *rsa.PublicKey:
		bits := k.N.BitLen()
		return RS256, bits >= 2048 && bits <= 4096 && k.E >= 3 && k.E%2 == 1
	}
	return "", false
}

// jwk is a public JWK, with the members of the three kinds of key.
type jwk struct {
	KTY string `json:"kty"`
	Crv string `json:"crv"`
	X   string `json:"x"`
	Y   string `json:"y"`
	N   string `json:"n"`
	E   string `json:"e"`
	D   string `json:"d"`
	Alg string `json:"alg"`
}

func parseJWK(s string) (crypto.PublicKey, error) {
	var j jwk
	if json.Unmarshal([]byte(s), &j) != nil || j.D != "" {
		// A private key is refused, lest it be kept.
		return nil, errUnsupportedKey
	}
	decode := base64.RawURLEncoding.Strict().DecodeString
	var public crypto.PublicKey
	switch j.KTY {
	case "EC":
		x, errX := decode(j.X)
		y, errY := decode(j.Y)
		if j.Crv != "P-256" || errX != nil || errY != nil || len(x) != 32 || len(y) != 32 {
			return nil, errUnsupportedKey
		}
		k, err := ecdsa.ParseUncompressedPublicKey(elliptic.P256(), append(append([]byte{4}, x...), y...))
		if err != nil {
			return nil, errUnsupportedKey
		}
		public = k
	case "OKP":
		x, err := decode(j.X)
		if j.Crv != "Ed25519" || err != nil || len(x) != ed25519.PublicKeySize {
			return nil, errUnsupportedKey
		}
		public = ed25519.PublicKey(x)
	case "RSA":
		n, errN := decode(j.N)
		e, errE := decode(j.E)
		exponent := new(big.Int).SetBytes(e)
		if errN != nil || errE != nil || exponent.BitLen() > 31 {
			return nil, errUnsupportedKey
		}
		public = &rsa.PublicKey{N: new(big.Int).SetBytes(n), E: int(exponent.Int64())}
	default:
		return nil, errUnsupportedKey
	}
	if alg, ok := algorithmOf(public); !ok || j.Alg != "" && j.Alg != alg {
		return nil, errUnsupportedKey
	}
	return public, nil
}

// Thumbprint returns the RFC 7638 JWK thumbprint of a key that NewKey
// accepts, in unpadded base64url: the SHA-256 of the required members of
// its JWK, in lexicographic order and without whitespace.
func Thumbprint(public crypto.PublicKey) string {
	encode := base64.RawURLEncoding.EncodeToString
	// The fields are in the order RFC 7638 requires.
	var members struct {
		Crv string `json:"crv,omitempty"`
		E   string `json:"e,omitempty"`
		KTY string `json:"kty"`
		N   string `json:"n,omitempty"`
		X   string `json:"x,omitempty"`
		Y   string `json:"y,omitempty"`
	}
	switch k := public.(type) {
	case *ecdsa.PublicKey:
		point, _ := k.Bytes()
		members.Crv, members.KTY, members.X, members.Y = "P-256", "EC", encode(point[1:33]), encode(point[33:])
	case ed25519.PublicKey:
		members.Crv, members.KTY, members.X = "Ed25519", "OKP", encode(k)
	case *rsa.PublicKey:
		members.E, members.KTY, members.N = encode(big.NewInt(int64(k.E)).Bytes()), "RSA", encode(k.N.Bytes())
	}
	data, _ := json.Marshal(members)
	sum := sha256.Sum256(data)
	return encode(sum[:])
}
