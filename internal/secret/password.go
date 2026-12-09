// Package secret handles password hashes, opaque credentials, and encrypted keys.
package secret

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"runtime"
	"strings"
	"unicode"

	"github.com/luminyra/conc"
	"github.com/luminyra/veto"
	"golang.org/x/crypto/argon2"
)

const (
	saltLength = 16
	hashLength = 32
)

type passwordParams struct {
	memory uint32
	rounds uint32
	lanes  uint8
}

func (p passwordParams) String() string {
	return fmt.Sprintf("m=%d,t=%d,p=%d", p.memory, p.rounds, p.lanes)
}

// Passwords bounds concurrent Argon2id operations in a ward process.
type Passwords struct {
	params passwordParams
	limit  *conc.Semaphore
}

// NewPasswords uses the ward password profile and the process's GOMAXPROCS.
func NewPasswords() *Passwords {
	return &Passwords{
		params: passwordParams{memory: 19_456, rounds: 2, lanes: 1},
		limit:  conc.NewSemaphore(int64(runtime.GOMAXPROCS(0))),
	}
}

var (
	minPassword = veto.MinRunes(12)
	maxPassword = veto.MaxRunes(128)
)

// ValidatePassword checks the password policy and reports violations on field.
func ValidatePassword(field, password, email string) error {
	return veto.Field(field, password, minPassword, maxPassword, veto.Printable, func(value string) error {
		if subtle.ConstantTimeCompare([]byte(fold(value)), []byte(fold(email))) == 1 {
			return veto.Fail("PASSWORD_EQUALS_EMAIL", "must differ from the email address")
		}
		return nil
	})
}

func fold(value string) string {
	return strings.Map(func(r rune) rune {
		first := r
		for next := unicode.SimpleFold(r); next != r; next = unicode.SimpleFold(next) {
			first = min(first, next)
		}
		return first
	}, value)
}

var errPasswordHash = errors.New("ward: invalid password hash")

type passwordHash struct {
	params passwordParams
	salt   [saltLength]byte
	digest [hashLength]byte
}

// Hash creates a salted Argon2id PHC string with the current profile.
func (p *Passwords) Hash(ctx context.Context, password string) (string, error) {
	var salt [saltLength]byte
	rand.Read(salt[:])
	digest, err := p.derive(ctx, password, salt[:], p.params)
	if err != nil {
		return "", err
	}
	enc := base64.RawStdEncoding
	return fmt.Sprintf("$argon2id$v=%d$%s$%s$%s", argon2.Version, p.params, enc.EncodeToString(salt[:]), enc.EncodeToString(digest)), nil
}

// Verify checks a PHC string and reports whether a matching hash needs replacement.
// An empty PHC string performs the same work with a dummy hash and never matches.
func (p *Passwords) Verify(ctx context.Context, password, encoded string) (matched, rehash bool, err error) {
	stored := passwordHash{params: p.params}
	if encoded != "" {
		stored, err = parsePasswordHash(encoded)
		if err != nil {
			return false, false, err
		}
	}
	digest, err := p.derive(ctx, password, stored.salt[:], stored.params)
	if err != nil {
		return false, false, err
	}
	matched = subtle.ConstantTimeCompare(digest, stored.digest[:]) == 1 && encoded != ""
	return matched, matched && stored.params != p.params, nil
}

func (p *Passwords) derive(ctx context.Context, password string, salt []byte, params passwordParams) ([]byte, error) {
	if err := p.limit.Acquire(ctx, 1); err != nil {
		return nil, err
	}
	defer p.limit.Release(1)
	return argon2.IDKey([]byte(password), salt, params.rounds, params.memory, params.lanes, hashLength), nil
}

func parsePasswordHash(value string) (passwordHash, error) {
	var stored passwordHash
	parts := strings.SplitN(value, "$", 7)
	if len(parts) != 6 || parts[0] != "" || parts[1] != "argon2id" || parts[2] != "v=19" {
		return stored, errPasswordHash
	}
	p := &stored.params
	if _, err := fmt.Sscanf(parts[3], "m=%d,t=%d,p=%d", &p.memory, &p.rounds, &p.lanes); err != nil || p.String() != parts[3] {
		return stored, errPasswordHash
	}
	// Keep malformed stored hashes from exhausting the process during verification.
	if p.lanes == 0 || p.lanes > 16 || p.memory < 8*uint32(p.lanes) || p.memory > 128*1024 || p.rounds == 0 || p.rounds > 16 {
		return stored, errPasswordHash
	}
	enc := base64.RawStdEncoding.Strict()
	if len(parts[4]) != enc.EncodedLen(saltLength) || len(parts[5]) != enc.EncodedLen(hashLength) {
		return stored, errPasswordHash
	}
	salt, saltErr := enc.DecodeString(parts[4])
	digest, digestErr := enc.DecodeString(parts[5])
	if saltErr != nil || digestErr != nil {
		return stored, errPasswordHash
	}
	copy(stored.salt[:], salt)
	copy(stored.digest[:], digest)
	return stored, nil
}
