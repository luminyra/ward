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

// rejections is an Authenticator that remembers the tokens it rejected.
type rejections struct {
	next   Authenticator
	tokens *memo.Cache[[sha256.Size]byte, struct{}]
}

// RememberRejections returns next, refusing a token that it rejected a
// moment ago without asking it again. Telling that a session ended takes a
// database lookup, and a request is refused before it counts against any
// rate limit, so a client could otherwise repeat such a token without
// bound. It remembers up to capacity tokens, by their hashes.
func RememberRejections(next Authenticator, capacity int) (Authenticator, error) {
	tokens, err := memo.New(memo.Config[[sha256.Size]byte, struct{}]{Capacity: capacity, TTL: rejectedTTL})
	if err != nil {
		return nil, err
	}
	return rejections{next: next, tokens: tokens}, nil
}

func (r rejections) Authenticate(ctx context.Context, accessToken string) (session.Identity, error) {
	digest := sha256.Sum256([]byte(accessToken))
	if r.tokens.Has(digest) {
		return session.Identity{}, session.ErrInvalidAccessToken
	}
	who, err := r.next.Authenticate(ctx, accessToken)
	if errors.Is(err, session.ErrInvalidAccessToken) {
		r.tokens.Set(digest, struct{}{})
	}
	return who, err
}
