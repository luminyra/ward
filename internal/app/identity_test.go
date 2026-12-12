package app

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
	"uuid"

	"github.com/luminyra/resil"
	"github.com/luminyra/seal"
	"github.com/luminyra/trans/rpc"
	"github.com/luminyra/trans/rpc/mw"
	wardv1 "github.com/luminyra/ward/api/ward/v1"
	"github.com/luminyra/ward/internal/auth"
	"github.com/luminyra/ward/internal/guard"
	"github.com/luminyra/ward/internal/oauth"
	"github.com/luminyra/ward/internal/secret"
	"google.golang.org/grpc"
	"google.golang.org/grpc/metadata"
)

type tenantReader struct {
	wardv1.UnimplementedTenantServiceServer
	read func(context.Context, *wardv1.GetTenantRequest) (*wardv1.Tenant, error)
}

func (s tenantReader) GetTenant(ctx context.Context, req *wardv1.GetTenantRequest) (*wardv1.Tenant, error) {
	return s.read(ctx, req)
}

func TestConsumerForwardsVerifiedIdentity(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	const issuer = "https://ward.example.test"
	tenantID := uuid.NewV7().String()
	userID, serviceID := uuid.NewV7().String(), uuid.NewV7().String()
	scope := []string{"ward.tenants.read"}
	audience := []string{"api"}
	key, err := seal.GenerateKey("EdDSA")
	if err != nil {
		t.Fatal("cannot generate the identity fixture key")
	}
	ring, err := seal.NewKeyRing(key)
	if err != nil {
		t.Fatal("cannot initialize the fixture key ring")
	}
	signer, err := seal.NewSigner(seal.SignerConfig{Issuer: issuer, Keys: ring})
	if err != nil {
		t.Fatal("cannot configure the fixture signer")
	}
	issue := func(subject, kind string) string {
		t.Helper()
		token, err := signer.Sign(ctx, seal.Token{
			Subject: subject, Tenant: tenantID, Audience: audience, Scopes: scope,
			Extra: map[string]any{"kind": kind},
		})
		if err != nil {
			t.Fatal("cannot sign a fixture identity")
		}
		return token
	}
	userToken, serviceToken := issue(userID, "user"), issue(serviceID, "service")
	clientID, clientSecret := secret.NewClientID(), secret.NewClientSecret()
	digest := secret.Digest(clientSecret)
	limiter, err := resil.NewLimiter(resil.LimiterConfig{Rate: 50, Burst: 100})
	if err != nil {
		t.Fatal("cannot configure the fixture rate limiter")
	}
	ward := http.NewServeMux()
	oauth.Mount(ward, issuer, limiter, func(_ context.Context, id, candidate string, scopes []string) (auth.ClientToken, error) {
		if id != clientID || !secret.Matches(candidate, digest[:]) {
			return auth.ClientToken{}, auth.ErrInvalidClient
		}
		if len(scopes) != 1 || scopes[0] != scope[0] {
			return auth.ClientToken{}, auth.ErrInvalidScope
		}
		return auth.ClientToken{AccessToken: serviceToken, TokenType: "Bearer", ExpiresIn: 900, Scope: scope[0]}, nil
	}, ring.Handler(5*time.Minute), nil)
	server := httptest.NewServer(ward)
	defer server.Close()

	startService := func(read tenantReader) *rpc.Endpoint {
		t.Helper()
		verify, err := seal.NewVerifier(seal.VerifierConfig{
			Issuer: issuer, Audience: audience, Keys: seal.JWKS(server.URL+"/.well-known/jwks.json", seal.JWKSConfig{}),
		})
		if err != nil {
			t.Fatal("cannot configure the remote JWKS verifier")
		}
		unary, stream := mw.ServerChain(
			mw.Authenticate(verify.Authenticate), mw.Authorize(seal.RequireScopes),
			mw.Server{Unary: guard.Tenant(tenantID)},
		)
		endpoint := rpc.NewEndpoint("127.0.0.1:0", rpc.Options{UnaryInterceptors: unary, StreamInterceptors: stream})
		t.Cleanup(func() { _ = endpoint.Close() })
		wardv1.RegisterTenantServiceServer(endpoint.Server(), read)
		if err := endpoint.Start(ctx); err != nil {
			t.Fatal("cannot start the identity fixture service")
		}
		return endpoint
	}

	type observed struct{ subject, tenant, bearer string }
	calls := make(chan observed, 2)
	downstream := startService(tenantReader{read: func(ctx context.Context, req *wardv1.GetTenantRequest) (*wardv1.Tenant, error) {
		claims, _ := seal.FromContext(ctx)
		token, err := seal.Forward(nil).Token(ctx)
		if err != nil {
			return nil, err
		}
		calls <- observed{claims.Subject, claims.Tenant, token}
		return &wardv1.Tenant{Id: req.GetTenantId()}, nil
	}})
	fallback, err := seal.ClientCredentials(seal.ClientConfig{
		TokenURL: server.URL + "/oauth2/token", ClientID: clientID, ClientSecret: clientSecret, Scopes: scope,
	})
	if err != nil {
		t.Fatal("cannot configure service client credentials")
	}
	unary, stream := mw.ClientChain(mw.Bearer(seal.Forward(fallback)))
	downConn, err := rpc.Dial(downstream.Addr().String(), rpc.ClientOptions{UnaryInterceptors: unary, StreamInterceptors: stream})
	if err != nil {
		t.Fatal("cannot dial the downstream fixture")
	}
	defer downConn.Close()
	downClient := wardv1.NewTenantServiceClient(downConn)
	incoming := startService(tenantReader{read: func(ctx context.Context, req *wardv1.GetTenantRequest) (*wardv1.Tenant, error) {
		return downClient.GetTenant(ctx, req)
	}})
	conn, err := rpc.Dial(incoming.Addr().String(), rpc.ClientOptions{})
	if err != nil {
		t.Fatal("cannot dial the consumer fixture")
	}
	defer conn.Close()
	request := &wardv1.GetTenantRequest{TenantId: tenantID}
	requestContext := metadata.AppendToOutgoingContext(ctx, "authorization", "Bearer "+userToken, "x-tenant", uuid.NewV7().String())
	if _, err := wardv1.NewTenantServiceClient(conn).GetTenant(requestContext, request, grpc.WaitForReady(true)); err != nil {
		t.Fatal("consumer did not authorize and forward the verified user")
	}
	if _, err := downClient.GetTenant(ctx, request, grpc.WaitForReady(true)); err != nil {
		t.Fatal("background transport did not obtain a service identity")
	}
	for _, want := range []observed{{userID, tenantID, userToken}, {serviceID, tenantID, serviceToken}} {
		select {
		case got := <-calls:
			if got != want {
				t.Fatal("downstream received a different verified identity")
			}
		case <-ctx.Done():
			t.Fatal("downstream did not receive an authenticated request")
		}
	}
}
