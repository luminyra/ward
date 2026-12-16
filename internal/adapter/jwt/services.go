package jwt

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/luminyra/seal"
	"github.com/luminyra/seal/workload"
	"github.com/luminyra/ward/pkg/clock"
)

// ServiceAccount is a service of the platform that ward issues service
// tokens to, by the client credentials grant.
type ServiceAccount struct {
	// Name is the service's name, its client ID.
	Name string
	// SecretHash is the hex SHA-256 of its secret.
	SecretHash string
	// Audiences are the services it may call; the first is the default.
	Audiences []string
	// Scopes are those it may ask for; a request without scope gets all.
	Scopes []string
}

// Errors of Services.Issue, as RFC 6749 names them.
var (
	ErrInvalidClient = errors.New("invalid_client")
	ErrInvalidTarget = errors.New("invalid_target")
	ErrInvalidScope  = errors.New("invalid_scope")
)

// Services issues service tokens: RFC 9068 access tokens signed with the
// access token keys, whose subject is the SPIFFE ID of the service, whose
// audience is the service called, and whose client_id is the service's
// name. Their audiences are service names, never the app IDs of user
// tokens, so neither passes for the other.
type Services struct {
	signer   *seal.Signer
	domain   string
	ttl      time.Duration
	clock    clock.Clock
	accounts map[string]account

	mu      sync.Mutex
	sources map[string]*localSource
}

type account struct {
	ServiceAccount
	hash [sha256.Size]byte
}

// NewServices signs as issuer for the accounts of trustDomain.
func NewServices(issuer string, keys Keys, trustDomain string, ttl time.Duration, accounts []ServiceAccount, clk clock.Clock) (*Services, error) {
	signer, err := seal.NewSigner(seal.SignerConfig{Issuer: issuer, Keys: keys.Access, TTL: ttl, MaxTTL: ttl, Type: seal.AccessTokenType, Now: clk.Now})
	if err != nil {
		return nil, err
	}
	s := &Services{signer: signer, domain: trustDomain, ttl: ttl, clock: clk, accounts: map[string]account{}, sources: map[string]*localSource{}}
	for _, a := range accounts {
		hash, err := hex.DecodeString(a.SecretHash)
		if err != nil || len(hash) != sha256.Size {
			return nil, fmt.Errorf("service account %s: secret_hash must be a hex SHA-256", a.Name)
		}
		s.accounts[a.Name] = account{ServiceAccount: a, hash: [sha256.Size]byte(hash)}
	}
	return s, nil
}

// Supported reports whether there is an account to issue tokens to.
func (s *Services) Supported() bool { return s != nil && len(s.accounts) > 0 }

// Issue checks the secret of the service id and returns a token for
// audience, or its default audience when empty, with the scopes asked
// for, space-separated, or all its scopes.
func (s *Services) Issue(ctx context.Context, id, secret, audience, scope string) (string, time.Duration, []string, error) {
	a, ok := s.accounts[id]
	given := sha256.Sum256([]byte(secret))
	// Compare even for an unknown name, so that timing says nothing.
	if subtle.ConstantTimeCompare(given[:], a.hash[:]) != 1 || !ok || secret == "" {
		return "", 0, nil, ErrInvalidClient
	}
	if audience == "" && len(a.Audiences) > 0 {
		audience = a.Audiences[0]
	}
	if !slices.Contains(a.Audiences, audience) {
		return "", 0, nil, ErrInvalidTarget
	}
	scopes := a.Scopes
	if scope != "" {
		scopes = strings.Fields(scope)
		for _, sc := range scopes {
			if !slices.Contains(a.Scopes, sc) {
				return "", 0, nil, ErrInvalidScope
			}
		}
	}
	token, err := s.sign(ctx, id, audience, scopes)
	return token, s.ttl, scopes, err
}

func (s *Services) sign(ctx context.Context, service, audience string, scopes []string) (string, error) {
	return s.signer.Sign(ctx, seal.Token{
		Subject: workload.ID(s.domain, service), Audience: []string{audience}, Scopes: scopes,
		Extra: map[string]any{"client_id": service},
	})
}

// Source returns service tokens of ward itself for audience, signed in
// process and renewed when half their lifetime is gone.
func (s *Services) Source(audience string) seal.TokenSource {
	s.mu.Lock()
	defer s.mu.Unlock()
	if src, ok := s.sources[audience]; ok {
		return src
	}
	src := &localSource{services: s, audience: audience}
	s.sources[audience] = src
	return src
}

type localSource struct {
	services *Services
	audience string

	mu      sync.Mutex
	token   string
	renewAt time.Time
}

func (l *localSource) Token(ctx context.Context) (string, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.services.clock.Now()
	if l.token != "" && now.Before(l.renewAt) {
		return l.token, nil
	}
	token, err := l.services.sign(ctx, "ward", l.audience, nil)
	if err != nil {
		return "", err
	}
	l.token, l.renewAt = token, now.Add(l.services.ttl/2)
	return token, nil
}
