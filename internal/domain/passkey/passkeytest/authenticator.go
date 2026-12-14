// Package passkeytest is an authenticator in memory, which answers WebAuthn
// options as a device and its browser do. It writes what it sends apart from
// the code under test.
package passkeytest

import (
	"crypto"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"math/big"
)

// Authenticator holds one passkey. Change its fields to make it misbehave.
type Authenticator struct {
	// Origin is where the browser says it is.
	Origin string
	// Flags are what it says of its user: present and verified, by default.
	Flags byte
	// Count is the signature counter, sent as it is; zero counts nothing.
	Count uint32
	// CrossOrigin is what the browser says of the frame it asks from.
	CrossOrigin bool
	// RPID overrides the domain it signs for.
	RPID string
	// ID names the passkey.
	ID []byte
	// UserHandle is whose it is, as registration told it.
	UserHandle []byte

	key crypto.Signer
}

// New makes an authenticator with an ES256 key, used from origin.
func New(origin string) *Authenticator {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		panic(err)
	}
	return newWith(origin, key)
}

// NewEd25519 is New with an EdDSA key.
func NewEd25519(origin string) *Authenticator {
	_, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		panic(err)
	}
	return newWith(origin, key)
}

// NewRSA is New with an RS256 key of the size.
func NewRSA(origin string, bits int) *Authenticator {
	key, err := rsa.GenerateKey(rand.Reader, bits)
	if err != nil {
		panic(err)
	}
	return newWith(origin, key)
}

func newWith(origin string, key crypto.Signer) *Authenticator {
	id := make([]byte, 16)
	rand.Read(id)
	return &Authenticator{Origin: origin, Flags: 0x05, ID: id, key: key}
}

// options are the fields of either kind of options that an authenticator
// reads.
type options struct {
	Challenge string `json:"challenge"`
	RPID      string `json:"rpId"`
	RP        struct {
		ID string `json:"id"`
	} `json:"rp"`
	User struct {
		ID string `json:"id"`
	} `json:"user"`
}

func read(given any) options {
	data, err := json.Marshal(given)
	if err != nil {
		panic(err)
	}
	var o options
	if err := json.Unmarshal(data, &o); err != nil {
		panic(err)
	}
	return o
}

var b64 = base64.RawURLEncoding.EncodeToString

func (a *Authenticator) client(ceremony, challenge string) []byte {
	data, err := json.Marshal(map[string]any{"type": ceremony, "challenge": challenge, "origin": a.Origin, "crossOrigin": a.CrossOrigin})
	if err != nil {
		panic(err)
	}
	return data
}

func (a *Authenticator) authData(rpID string, flags byte) []byte {
	if a.RPID != "" {
		rpID = a.RPID
	}
	hash := sha256.Sum256([]byte(rpID))
	data := append(hash[:], flags)
	return binary.BigEndian.AppendUint32(data, a.Count)
}

func (a *Authenticator) answer(response map[string]any) []byte {
	data, err := json.Marshal(map[string]any{"id": b64(a.ID), "rawId": b64(a.ID), "type": "public-key", "response": response})
	if err != nil {
		panic(err)
	}
	return data
}

// Register answers creation options with a RegistrationResponseJSON.
func (a *Authenticator) Register(creation any) []byte {
	o := read(creation)
	handle, err := base64.RawURLEncoding.DecodeString(o.User.ID)
	if err != nil {
		panic(err)
	}
	a.UserHandle = handle
	data := a.authData(o.RP.ID, a.Flags|0x40)
	data = append(data, make([]byte, 16)...)                      // The model's ID, unsaid.
	data = binary.BigEndian.AppendUint16(data, uint16(len(a.ID))) //nolint:gosec // At most 1023 bytes.
	data = append(data, a.ID...)
	data = append(data, a.coseKey()...)
	object := header(5, 3)
	object = append(object, text("fmt")...)
	object = append(object, text("none")...)
	object = append(object, text("attStmt")...)
	object = append(object, header(5, 0)...)
	object = append(object, text("authData")...)
	object = append(object, byteString(data)...)
	return a.answer(map[string]any{"clientDataJSON": b64(a.client("webauthn.create", o.Challenge)), "attestationObject": b64(object)})
}

// Assert answers request options with an AuthenticationResponseJSON.
func (a *Authenticator) Assert(request any) []byte {
	o := read(request)
	client, data := a.client("webauthn.get", o.Challenge), a.authData(o.RPID, a.Flags)
	digest := sha256.Sum256(client)
	signed := append(append([]byte{}, data...), digest[:]...)
	var (
		signature []byte
		err       error
	)
	if _, ok := a.key.(ed25519.PrivateKey); ok {
		signature, err = a.key.Sign(rand.Reader, signed, crypto.Hash(0))
	} else {
		sum := sha256.Sum256(signed)
		signature, err = a.key.Sign(rand.Reader, sum[:], crypto.SHA256)
	}
	if err != nil {
		panic(err)
	}
	return a.answer(map[string]any{
		"clientDataJSON": b64(client), "authenticatorData": b64(data), "signature": b64(signature), "userHandle": b64(a.UserHandle),
	})
}

// coseKey writes the public key as a COSE_Key.
func (a *Authenticator) coseKey() []byte {
	pair := func(m []byte, label int64, value []byte) []byte {
		return append(append(m, integer(label)...), value...)
	}
	switch public := a.key.Public().(type) {
	case *ecdsa.PublicKey:
		point, err := public.Bytes()
		if err != nil {
			panic(err)
		}
		m := header(5, 5)
		m = pair(m, 1, integer(2))
		m = pair(m, 3, integer(-7))
		m = pair(m, -1, integer(1))
		m = pair(m, -2, byteString(point[1:33]))
		return pair(m, -3, byteString(point[33:]))
	case ed25519.PublicKey:
		m := header(5, 4)
		m = pair(m, 1, integer(1))
		m = pair(m, 3, integer(-8))
		m = pair(m, -1, integer(6))
		return pair(m, -2, byteString(public))
	case *rsa.PublicKey:
		m := header(5, 4)
		m = pair(m, 1, integer(3))
		m = pair(m, 3, integer(-257))
		m = pair(m, -1, byteString(public.N.Bytes()))
		return pair(m, -2, byteString(big.NewInt(int64(public.E)).Bytes()))
	}
	panic("passkeytest: unknown key")
}

// header writes the first bytes of a CBOR item of the major type.
func header(major byte, n uint64) []byte {
	switch {
	case n < 24:
		return []byte{major<<5 | byte(n)}
	case n < 1<<8:
		return []byte{major<<5 | 24, byte(n)}
	case n < 1<<16:
		return binary.BigEndian.AppendUint16([]byte{major<<5 | 25}, uint16(n))
	}
	return binary.BigEndian.AppendUint32([]byte{major<<5 | 26}, uint32(n)) //nolint:gosec // Test data is small.
}

func integer(n int64) []byte {
	if n < 0 {
		return header(1, uint64(-1-n))
	}
	return header(0, uint64(n))
}

func byteString(b []byte) []byte { return append(header(2, uint64(len(b))), b...) }

func text(s string) []byte { return append(header(3, uint64(len(s))), s...) }
