package rpc

import (
	"context"
	"crypto/sha256"
	"errors"
	"time"

	"github.com/luminyra/memo"
	"github.com/luminyra/ward/internal/domain/session"
)

// rejectedTTL is how long a rejected access token is refused without another
// look. It is short, because an instance whose clock lags can reject a token
// that is merely new.
const rejectedTTL = time.Minute

// Rejections is an Authenticator that remembers the tokens it rejected. It
// reports its cache like a memo.Cache, for metrics: a hit is a token
// refused again without a lookup.
type Rejections struct {
	next   Authenticator
	tokens *memo.Cache[[sha256.Size]byte, struct{}]
}

// RememberRejections returns next, refusing a token that it rejected a
// moment ago without asking it again. Telling that a session ended takes a
// database lookup, and a request is refused before it counts against any
// rate limit, so a client could otherwise repeat such a token without
// bound. It remembers up to capacity tokens, by their hashes.
func RememberRejections(next Authenticator, capacity int) (*Rejections, error) {
	tokens, err := memo.New(memo.Config[[sha256.Size]byte, struct{}]{Capacity: capacity, TTL: rejectedTTL})
	if err != nil {
		return nil, err
	}
	return &Rejections{next: next, tokens: tokens}, nil
}

// Authenticate refuses a token rejected a moment ago, and asks next about
// any other.
func (r *Rejections) Authenticate(ctx context.Context, accessToken string) (session.Identity, error) {
	digest := sha256.Sum256([]byte(accessToken))
	// Get, unlike Has, counts hits and misses for Stats; without a Loader it
	// never loads.
	if _, rejected, _ := r.tokens.Get(ctx, digest); rejected {
		return session.Identity{}, session.ErrInvalidAccessToken
	}
	who, err := r.next.Authenticate(ctx, accessToken)
	if errors.Is(err, session.ErrInvalidAccessToken) {
		r.tokens.Set(digest, struct{}{})
	}
	return who, err
}

// Stats returns the counters of the remembered tokens.
func (r *Rejections) Stats() memo.Stats { return r.tokens.Stats() }

// Len returns how many tokens are remembered.
func (r *Rejections) Len() int { return r.tokens.Len() }

// Cost is always zero: tokens are counted, not weighed.
func (r *Rejections) Cost() int64 { return r.tokens.Cost() }
