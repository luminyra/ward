package identity

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"time"
	"uuid"
)

// The lifetimes of the two waits of a sign-in with a provider.
const (
	// RedirectLifetime is how long a user may take at the provider.
	RedirectLifetime = 10 * time.Minute
	// LinkLifetime is how long an identity waits for its account's owner to
	// sign in and take it.
	LinkLifetime = 10 * time.Minute
)

// ErrNoFlow reports an unknown, used or expired sign-in with a provider.
var ErrNoFlow = errors.New("identity: no such sign-in under way")

// Flow is a sign-in with a provider under way, which the browser that holds
// its token finishes. It first waits for the provider to answer; one whose
// answer names no account then waits, with External set, for the user to
// sign in another way and link it.
type Flow struct {
	Digest [sha256.Size]byte
	AppID  uuid.UUID
	// Query is that of the authorization request to go back to.
	Query string
	// Provider, Nonce and Verifier are those of the request to the provider.
	Provider, Nonce, Verifier string
	// Variant is the WeChat app that a WeChat provider's sign-in uses, and
	// empty for others.
	Variant string
	// LinkTo, if set, is the signed-on user who asked to link the provider
	// to their account.
	LinkTo    uuid.UUID
	External  *External
	ExpiresAt time.Time
}

// NewToken returns the token of a new flow and the digest it is kept by.
func NewToken() (string, [sha256.Size]byte) {
	token := rand.Text()
	return token, Digest(token)
}

// Digest is what a flow of the token is kept by.
func Digest(token string) [sha256.Size]byte { return sha256.Sum256([]byte(token)) }

// FlowRepository keeps flows until they are used or expire.
type FlowRepository interface {
	Add(ctx context.Context, f *Flow) error
	// Get returns the flow, expired or not, or ErrNoFlow.
	Get(ctx context.Context, digest [sha256.Size]byte) (*Flow, error)
	// Take deletes and returns it, so that it is used once.
	Take(ctx context.Context, digest [sha256.Size]byte) (*Flow, error)
}
