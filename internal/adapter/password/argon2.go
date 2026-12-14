// Package password hashes passwords for storage.
package password

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"regexp"
	"runtime"
	"strings"

	"github.com/luminyra/conc"
	"golang.org/x/crypto/argon2"
	"golang.org/x/crypto/bcrypt"
)

// The lengths of the salt and digest that Hash makes. Hashes made elsewhere
// may use others, within maxLength.
const (
	saltLength = 16
	hashLength = 32

	minSaltLength, minHashLength = 8, 16
	maxLength                    = 64
)

type passwordParams struct {
	memory uint32
	rounds uint32
	lanes  uint8
}

func (p passwordParams) String() string {
	return fmt.Sprintf("m=%d,t=%d,p=%d", p.memory, p.rounds, p.lanes)
}

// Argon2Hasher hashes passwords with Argon2id and bounds concurrent
// derivations to GOMAXPROCS, because each one holds 19 MiB, or as much as an
// imported hash asks, up to 128 MiB. It also checks hashes made elsewhere,
// for users moved to ward.
type Argon2Hasher struct {
	params passwordParams
	limit  *conc.Semaphore
}

// NewArgon2Hasher uses the OWASP minimum profile: 19 MiB, two
// iterations, one lane.
func NewArgon2Hasher() *Argon2Hasher {
	return &Argon2Hasher{
		params: passwordParams{memory: 19_456, rounds: 2, lanes: 1},
		limit:  conc.NewSemaphore(int64(runtime.GOMAXPROCS(0))),
	}
}

var errPasswordHash = errors.New("password: invalid hash")

type passwordHash struct {
	params       passwordParams
	salt, digest []byte
}

// Hash creates a salted Argon2id PHC string with the current profile.
func (p *Argon2Hasher) Hash(ctx context.Context, password string) (string, error) {
	var salt [saltLength]byte
	rand.Read(salt[:])
	digest, err := p.derive(ctx, password, salt[:], p.params, hashLength)
	if err != nil {
		return "", err
	}
	enc := base64.RawStdEncoding
	return fmt.Sprintf("$argon2id$v=%d$%s$%s$%s", argon2.Version, p.params, enc.EncodeToString(salt[:]), enc.EncodeToString(digest)), nil
}

// Verify checks a PHC string, or a bcrypt hash, and reports whether a
// matching hash needs replacement, as every bcrypt one does. An empty string
// performs the same work with a dummy hash and never matches.
func (p *Argon2Hasher) Verify(ctx context.Context, password, encoded string) (matched, rehash bool, err error) {
	if isBcrypt(encoded) {
		matched, err = p.verifyBcrypt(ctx, password, encoded)
		return matched, matched, err
	}
	stored := passwordHash{params: p.params, salt: make([]byte, saltLength), digest: make([]byte, hashLength)}
	if encoded != "" {
		stored, err = parsePasswordHash(encoded)
		if err != nil {
			return false, false, err
		}
	}
	digest, err := p.derive(ctx, password, stored.salt, stored.params, len(stored.digest))
	if err != nil {
		return false, false, err
	}
	matched = subtle.ConstantTimeCompare(digest, stored.digest) == 1 && encoded != ""
	current := stored.params == p.params && len(stored.salt) == saltLength && len(stored.digest) == hashLength
	return matched, matched && !current, nil
}

// Supported reports whether Verify can check passwords against encoded: an
// Argon2id PHC string, or a bcrypt hash, within the costs ward will pay.
func (p *Argon2Hasher) Supported(encoded string) bool {
	if isBcrypt(encoded) {
		return true
	}
	_, err := parsePasswordHash(encoded)
	return err == nil
}

// bcryptHash is the shape of a bcrypt hash of a cost from 4 to 14, beyond
// which one check takes seconds.
var bcryptHash = regexp.MustCompile(`^\$2[aby]\$(0[4-9]|1[0-4])\$[./A-Za-z0-9]{53}$`)

func isBcrypt(encoded string) bool { return bcryptHash.MatchString(encoded) }

// verifyBcrypt checks a bcrypt hash, which looks at the first 72 bytes of a
// password only, as the system that made it did.
func (p *Argon2Hasher) verifyBcrypt(ctx context.Context, password, encoded string) (bool, error) {
	if err := p.limit.Acquire(ctx, 1); err != nil {
		return false, err
	}
	defer p.limit.Release(1)
	err := bcrypt.CompareHashAndPassword([]byte(encoded), []byte(password))
	if errors.Is(err, bcrypt.ErrMismatchedHashAndPassword) {
		return false, nil
	}
	if err != nil {
		return false, errPasswordHash
	}
	return true, nil
}

func (p *Argon2Hasher) derive(ctx context.Context, password string, salt []byte, params passwordParams, length int) ([]byte, error) {
	if err := p.limit.Acquire(ctx, 1); err != nil {
		return nil, err
	}
	defer p.limit.Release(1)
	return argon2.IDKey([]byte(password), salt, params.rounds, params.memory, params.lanes, uint32(length)), nil //nolint:gosec // At most maxLength.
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
	if len(parts[4]) > enc.EncodedLen(maxLength) || len(parts[5]) > enc.EncodedLen(maxLength) {
		return stored, errPasswordHash
	}
	salt, saltErr := enc.DecodeString(parts[4])
	digest, digestErr := enc.DecodeString(parts[5])
	if saltErr != nil || digestErr != nil || len(salt) < minSaltLength || len(digest) < minHashLength {
		return stored, errPasswordHash
	}
	stored.salt, stored.digest = salt, digest
	return stored, nil
}
