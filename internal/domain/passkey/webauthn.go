package passkey

import (
	"bytes"
	"crypto"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"slices"
	"strings"
)

// The COSE algorithms ward takes, best first.
const (
	algES256 = -7
	algEdDSA = -8
	algRS256 = -257
)

// The bits of authenticator data's flags.
const (
	flagUserPresent  = 0x01
	flagUserVerified = 0x04
	flagAttested     = 0x40
	flagExtensions   = 0x80
)

// maxCredentialID is the longest credential ID WebAuthn allows.
const maxCredentialID = 1023

// minRSABits and maxRSABits bound the RSA keys taken: checking a signature
// costs more than the square of the size.
const (
	minRSABits = 2048
	maxRSABits = 4096
)

// maxResponse bounds a device's answer, which is a few kilobytes at most.
const maxResponse = 64 << 10

// invalid is ErrInvalid with which check failed, for the log: a wrong origin
// or domain is the usual mistake of an app being set up.
func invalid(format string, args ...any) error {
	return fmt.Errorf("%w: "+format, append([]any{ErrInvalid}, args...)...)
}

// relyingParty is what a response must have been made for.
type relyingParty struct {
	id        string
	origins   []string
	challenge []byte
}

// encoded is binary data as WebAuthn's JSON carries it: base64url, which
// some libraries pad.
type encoded []byte

func (e *encoded) UnmarshalJSON(data []byte) error {
	var text string
	if err := json.Unmarshal(data, &text); err != nil {
		return err
	}
	decoded, err := base64.RawURLEncoding.DecodeString(strings.TrimRight(text, "="))
	*e = decoded
	return err
}

// response is a RegistrationResponseJSON or an AuthenticationResponseJSON.
type response struct {
	ID       encoded `json:"id"`
	Type     string  `json:"type"`
	Response struct {
		ClientDataJSON    encoded `json:"clientDataJSON"`
		AttestationObject encoded `json:"attestationObject"`
		AuthenticatorData encoded `json:"authenticatorData"`
		Signature         encoded `json:"signature"`
		UserHandle        encoded `json:"userHandle"`
	} `json:"response"`
}

func parse(data []byte) (response, error) {
	var r response
	if len(data) > maxResponse {
		return response{}, invalid("an answer of %d bytes", len(data))
	}
	if err := json.Unmarshal(data, &r); err != nil || r.Type != "public-key" || len(r.ID) == 0 || len(r.ID) > maxCredentialID {
		return response{}, invalid("not a public key credential in JSON form")
	}
	return r, nil
}

// checkClient checks what the client says it was asked to do, and where.
func (rp relyingParty) checkClient(data []byte, ceremony string) error {
	var client struct {
		Type        string  `json:"type"`
		Challenge   encoded `json:"challenge"`
		Origin      string  `json:"origin"`
		CrossOrigin bool    `json:"crossOrigin"`
	}
	switch err := json.Unmarshal(data, &client); {
	case err != nil || client.Type != ceremony:
		return invalid("client data is not of %s", ceremony)
	case !bytes.Equal(client.Challenge, rp.challenge):
		return invalid("signed another challenge")
	case client.CrossOrigin:
		return invalid("made in a frame of another origin")
	case !slices.Contains(rp.origins, client.Origin):
		return invalid("origin %.200q is not one of the app's", client.Origin)
	}
	return nil
}

// authData is what an authenticator signs of itself.
type authData struct {
	flags     byte
	signCount uint32
	// credentialID and key are set at registration.
	credentialID []byte
	key          crypto.PublicKey
}

// readAuthData reads authenticator data made for the relying party by an
// authenticator that saw the user and verified who they are.
func (rp relyingParty) readAuthData(data []byte) (authData, error) {
	const fixed = sha256.Size + 1 + 4
	want := sha256.Sum256([]byte(rp.id))
	if len(data) < fixed || !bytes.Equal(data[:sha256.Size], want[:]) {
		return authData{}, invalid("not made for the domain %s", rp.id)
	}
	a := authData{flags: data[sha256.Size], signCount: binary.BigEndian.Uint32(data[sha256.Size+1:])}
	if a.flags&flagUserPresent == 0 || a.flags&flagUserVerified == 0 {
		return authData{}, invalid("the device did not verify its user")
	}
	rest := data[fixed:]
	if a.flags&flagAttested != 0 {
		// The authenticator's model, its credential ID and public key.
		const head = 16 + 2
		if len(rest) < head {
			return authData{}, ErrInvalid
		}
		size := int(binary.BigEndian.Uint16(rest[16:]))
		if size == 0 || size > maxCredentialID || len(rest) < head+size {
			return authData{}, ErrInvalid
		}
		a.credentialID, rest = rest[head:head+size], rest[head+size:]
		item, after, err := decode(rest, 0)
		if err != nil {
			return authData{}, errors.Join(ErrInvalid, err)
		}
		if a.key, err = coseKey(item); err != nil {
			return authData{}, err
		}
		rest = after
	}
	if a.flags&flagExtensions != 0 {
		var err error
		if _, rest, err = decode(rest, 0); err != nil {
			return authData{}, errors.Join(ErrInvalid, err)
		}
	}
	if len(rest) != 0 {
		return authData{}, ErrInvalid
	}
	return a, nil
}

// coseKey reads a COSE_Key (RFC 9052) of one of the algorithms ward takes.
func coseKey(item any) (crypto.PublicKey, error) {
	m, ok := item.(map[any]any)
	if !ok {
		return nil, ErrInvalid
	}
	number := func(label int64) int64 { n, _ := m[label].(int64); return n }
	raw := func(label int64) []byte { b, _ := m[label].([]byte); return b }
	const kty, alg, crv, x, y = 1, 3, -1, -2, -3
	const n, e = -1, -2
	switch {
	case number(kty) == 2 && number(alg) == algES256 && number(crv) == 1 && len(raw(x)) == 32 && len(raw(y)) == 32:
		point := slices.Concat([]byte{4}, raw(x), raw(y))
		key, err := ecdsa.ParseUncompressedPublicKey(elliptic.P256(), point)
		if err != nil {
			return nil, ErrInvalid
		}
		return key, nil
	case number(kty) == 1 && number(alg) == algEdDSA && number(crv) == 6 && len(raw(x)) == ed25519.PublicKeySize:
		return ed25519.PublicKey(raw(x)), nil
	case number(kty) == 3 && number(alg) == algRS256:
		modulus, exponent := new(big.Int).SetBytes(raw(n)), new(big.Int).SetBytes(raw(e))
		if modulus.BitLen() < minRSABits || modulus.BitLen() > maxRSABits || !exponent.IsInt64() || exponent.Int64() < 3 || exponent.Int64() > 1<<31-1 {
			return nil, ErrInvalid
		}
		return &rsa.PublicKey{N: modulus, E: int(exponent.Int64())}, nil
	}
	return nil, invalid("a key of an algorithm not asked for")
}

// register checks a registration and returns the credential's ID, its public
// key in PKIX form and the authenticator's count. The attestation, which says
// what make of authenticator it is, is not asked for and not checked.
func (rp relyingParty) register(data []byte) (id, publicKey []byte, signCount uint32, err error) {
	r, err := parse(data)
	if err != nil {
		return nil, nil, 0, err
	}
	if err := rp.checkClient(r.Response.ClientDataJSON, "webauthn.create"); err != nil {
		return nil, nil, 0, err
	}
	item, rest, err := decode(r.Response.AttestationObject, 0)
	object, ok := item.(map[any]any)
	if err != nil || !ok || len(rest) != 0 {
		return nil, nil, 0, ErrInvalid
	}
	signed, ok := object["authData"].([]byte)
	if !ok {
		return nil, nil, 0, ErrInvalid
	}
	a, err := rp.readAuthData(signed)
	if err != nil {
		return nil, nil, 0, err
	}
	if a.key == nil || !bytes.Equal(a.credentialID, r.ID) {
		return nil, nil, 0, ErrInvalid
	}
	publicKey, err = x509.MarshalPKIXPublicKey(a.key)
	if err != nil {
		return nil, nil, 0, errors.Join(ErrInvalid, err)
	}
	return a.credentialID, publicKey, a.signCount, nil
}

// assert checks that r signs the challenge with the private half of
// publicKey, and returns the authenticator's count. What the authenticator
// wrote is read only once its signature holds.
func (rp relyingParty) assert(r response, publicKey []byte) (uint32, error) {
	if err := rp.checkClient(r.Response.ClientDataJSON, "webauthn.get"); err != nil {
		return 0, err
	}
	key, err := x509.ParsePKIXPublicKey(publicKey)
	if err != nil {
		return 0, err
	}
	client := sha256.Sum256(r.Response.ClientDataJSON)
	signed := slices.Concat(r.Response.AuthenticatorData, client[:])
	digest := sha256.Sum256(signed)
	signature := r.Response.Signature
	var valid bool
	switch key := key.(type) {
	case *ecdsa.PublicKey:
		valid = ecdsa.VerifyASN1(key, digest[:], signature)
	case ed25519.PublicKey:
		valid = ed25519.Verify(key, signed, signature)
	case *rsa.PublicKey:
		valid = rsa.VerifyPKCS1v15(key, crypto.SHA256, digest[:], signature) == nil
	}
	if !valid {
		return 0, invalid("wrong signature")
	}
	a, err := rp.readAuthData(r.Response.AuthenticatorData)
	if err != nil {
		return 0, err
	}
	return a.signCount, nil
}
