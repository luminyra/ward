package app

import (
	"context"
	"errors"
	"net/http"
	"sync/atomic"
	"time"

	"github.com/luminyra/seal"
	"github.com/luminyra/ward/internal/config"
	"github.com/luminyra/ward/internal/guard"
	"google.golang.org/grpc"
)

var errIdentityUnavailable = errors.New("ward: signing identity is not ready")

// identity is published after startup and holds the stable key ring. The key
// manager rotates the contents of that ring without replacing the verifier.
type identity struct {
	current atomic.Pointer[identityState]
}

type identityState struct {
	signer   *seal.Signer
	verifier *seal.Verifier
	tenant   grpc.UnaryServerInterceptor
	jwks     http.Handler
}

func (i *identity) initialize(cfg config.Config, ring *seal.KeyRing, platform string, clock func() time.Time) error {
	if ring == nil || ring.Active() == "" || platform == "" {
		return errIdentityUnavailable
	}
	signer, err := seal.NewSigner(seal.SignerConfig{
		Issuer: cfg.Issuer, Keys: ring, TTL: cfg.AccessTTL, MaxTTL: time.Hour, Type: "at+jwt", Now: clock,
	})
	if err != nil {
		return errIdentityUnavailable
	}
	verifier, err := seal.NewVerifier(seal.VerifierConfig{
		Issuer: cfg.Issuer, Audience: cfg.Audience, Algorithms: []string{"EdDSA", "ES256"}, Keys: ring, Now: clock,
	})
	if err != nil {
		return errIdentityUnavailable
	}
	i.current.Store(&identityState{
		signer: signer, verifier: verifier, tenant: guard.Tenant(platform), jwks: ring.Handler(5 * time.Minute),
	})
	return nil
}

func (i *identity) sign(ctx context.Context, token seal.Token) (string, error) {
	state := i.current.Load()
	if state == nil {
		return "", errIdentityUnavailable
	}
	return state.signer.Sign(ctx, token)
}

func (i *identity) authenticate(ctx context.Context, authorization string) (context.Context, error) {
	state := i.current.Load()
	if state == nil {
		return ctx, errIdentityUnavailable
	}
	return state.verifier.Authenticate(ctx, authorization)
}

func (i *identity) tenant(ctx context.Context, request any, info *grpc.UnaryServerInfo, next grpc.UnaryHandler) (any, error) {
	state := i.current.Load()
	if state == nil {
		return nil, errIdentityUnavailable
	}
	return state.tenant(ctx, request, info, next)
}

func (i *identity) serveJWKS(w http.ResponseWriter, r *http.Request) {
	state := i.current.Load()
	if state == nil {
		http.Error(w, "Signing identity is not ready.", http.StatusServiceUnavailable)
		return
	}
	state.jwks.ServeHTTP(w, r)
}
