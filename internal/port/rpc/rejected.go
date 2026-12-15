package rpc

import (
	"context"
	"crypto/sha256"
	"errors"
	"time"
	"uuid"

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
	tokens *memo.Cache[[sha256.Size]byte, uuid.UUID]
}

// RememberRejections returns next, refusing a token that it rejected a
// moment ago without asking it again. Telling that a session ended takes a
// database lookup, so cache the verified subject alongside the digest to
// preserve per-user lookup limits on subsequent rejections.
func RememberRejections(next Authenticator, capacity int) (*Rejections, error) {
	tokens, err := memo.New(memo.Config[[sha256.Size]byte, uuid.UUID]{Capacity: capacity, TTL: rejectedTTL})
	if err != nil {
		return nil, err
	}
	return &Rejections{next: next, tokens: tokens}, nil
}

// Authenticate refuses a token rejected a moment ago, and asks next about
// any other.
func (r *Rejections) Authenticate(ctx context.Context, accessToken string, check func(uuid.UUID) error) (session.Identity, error) {
	digest := sha256.Sum256([]byte(accessToken))
	// Get, unlike Has, counts hits and misses for Stats; without a Loader it
	// never loads.
	if id, rejected, _ := r.tokens.Get(ctx, digest); rejected {
		if check != nil {
			if err := check(id); err != nil {
				return session.Identity{}, err
			}
		}
		return session.Identity{}, session.ErrInvalidAccessToken
	}
	var subject uuid.UUID
	who, err := r.next.Authenticate(ctx, accessToken, func(id uuid.UUID) error {
		subject = id
		if check != nil {
			return check(id)
		}
		return nil
	})
	if errors.Is(err, session.ErrInvalidAccessToken) {
		r.tokens.Set(digest, subject)
	}
	return who, err
}

// Stats returns the counters of the remembered tokens.
func (r *Rejections) Stats() memo.Stats { return r.tokens.Stats() }

// Len returns how many tokens are remembered.
func (r *Rejections) Len() int { return r.tokens.Len() }

// Cost is always zero: tokens are counted, not weighed.
func (r *Rejections) Cost() int64 { return r.tokens.Cost() }
