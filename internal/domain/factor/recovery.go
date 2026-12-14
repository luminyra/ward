package factor

import (
	"crypto/rand"
	"crypto/sha256"
	"strings"
)

const (
	// recoveryCodes is how many codes a user is given at a time.
	recoveryCodes = 10
	// recoveryLength is the length of one without its hyphens: 80 bits, too
	// many to search should the digests leak.
	recoveryLength = 16
	// recoveryGroup is how many characters stand between hyphens.
	recoveryGroup = 4
)

// Digest is what ward keeps of a recovery code.
type Digest [sha256.Size]byte

// NewRecoveryCodes makes codes that each stand in for the authenticator
// once, such as "k3n7-q2mf-5xrd-8hwa", and their digests. The codes are shown to the
// user and not kept.
func NewRecoveryCodes() (codes []string, digests []Digest) {
	for range recoveryCodes {
		text := strings.ToLower(rand.Text()[:recoveryLength])
		groups := make([]string, 0, recoveryLength/recoveryGroup)
		for i := 0; i < recoveryLength; i += recoveryGroup {
			groups = append(groups, text[i:i+recoveryGroup])
		}
		code := strings.Join(groups, "-")
		codes = append(codes, code)
		digests = append(digests, RecoveryDigest(code))
	}
	return codes, digests
}

// RecoveryDigest is the digest of a code as a person types it: case, spaces
// and hyphens do not matter.
func RecoveryDigest(code string) Digest {
	plain := strings.NewReplacer("-", "", " ", "").Replace(strings.ToLower(code))
	return sha256.Sum256([]byte(plain))
}

// IsRecoveryCode tells a recovery code from an authenticator's six digits.
func IsRecoveryCode(code string) bool { return len(code) >= recoveryLength }
