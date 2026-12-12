package wardv1

import (
	"context"
	"io"
	"log/slog"
	"slices"
	"testing"

	"github.com/luminyra/seal"
	"github.com/luminyra/trans/rpc"
	"github.com/luminyra/trans/rpc/mw"
	"github.com/luminyra/ward/internal/guard"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/reflect/protoreflect"
)

func TestWardAccessMatrix(t *testing.T) {
	const (
		platformID = "01920000-0000-7000-8000-000000000002"
		otherID    = "01920000-0000-7000-8000-000000000003"
		issuer     = "https://ward.example.test"
	)
	key, err := seal.GenerateKey("EdDSA")
	if err != nil {
		t.Fatal("cannot create a fixture signing key")
	}
	ring, err := seal.NewKeyRing(key)
	if err != nil {
		t.Fatal("cannot initialize the fixture signing ring")
	}
	sign, err := seal.NewSigner(seal.SignerConfig{Issuer: issuer, Keys: ring})
	if err != nil {
		t.Fatal("cannot initialize the fixture signer")
	}
	audience := []string{"api"}
	verify, err := seal.NewVerifier(seal.VerifierConfig{Issuer: issuer, Audience: audience, Keys: ring})
	if err != nil {
		t.Fatal("cannot initialize the fixture verifier")
	}
	admin := []string{"ward.me", "ward.users.read", "ward.users.write", "ward.roles.read", "ward.roles.write",
		"ward.service_accounts.read", "ward.service_accounts.write", "ward.audit.read"}
	principals := []struct {
		name, tenant, kind string
		scopes             []string
	}{
		{"tenant-admin", fixtureTenantID, "user", admin},
		{"other-tenant-admin", otherID, "user", admin},
		{"platform-admin", platformID, "user", append(slices.Clone(admin), "ward.tenants.read", "ward.tenants.write")},
		{"user", fixtureTenantID, "user", []string{"ward.me"}},
		{"password-change", fixtureTenantID, "user", nil},
		{"service", fixtureTenantID, "service", []string{"ward.users.read"}},
		{"anonymous", "", "", nil},
	}
	contexts := make(map[string]context.Context, len(principals))
	for _, p := range principals {
		md := metadata.Pairs("x-tenant", fixtureTenantID)
		if p.kind != "" {
			token, err := sign.Sign(t.Context(), seal.Token{
				Subject: "fixture-" + p.name, Tenant: p.tenant, Audience: audience, Scopes: p.scopes,
				Extra: map[string]any{"kind": p.kind},
			})
			if err != nil {
				t.Fatal("cannot issue a fixture credential")
			}
			md.Set("authorization", "Bearer "+token)
		}
		contexts[p.name] = metadata.NewIncomingContext(t.Context(), md)
	}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	options := rpc.Options{UnaryInterceptors: []grpc.UnaryServerInterceptor{
		mw.Recover(logger).Unary, mw.Propagate().Unary, mw.Authenticate(verify.Authenticate).Unary,
		mw.Authorize(seal.RequireScopes).Unary, guard.Tenant(platformID),
	}}
	unary, _ := options.Interceptors()
	for _, entry := range serviceContracts() {
		service := entry.file.Services().Get(0)
		for methodName, access := range entry.methods {
			method := service.Methods().ByName(protoreflect.Name(methodName))
			request := validRequest(t, method.Input())
			info := &grpc.UnaryServerInfo{FullMethod: "/" + string(service.FullName()) + "/" + methodName}
			tenantScoped := method.Input().Fields().ByName("tenant_id") != nil
			for _, p := range principals {
				t.Run(methodName+"/"+p.name, func(t *testing.T) {
					want := codes.OK
					switch {
					case access == "public":
					case p.kind == "":
						want = codes.Unauthenticated
					case access != "" && !slices.Contains(p.scopes, access):
						want = codes.PermissionDenied
					case tenantScoped && p.name == "other-tenant-admin":
						want = codes.PermissionDenied
					}
					reached := false
					_, err := unary(contexts[p.name], request.Interface(), info, func(context.Context, any) (any, error) {
						reached = true
						return nil, nil
					})
					if status.Code(err) != want || reached != (want == codes.OK) {
						t.Fatalf("interceptor status = %s, want %s", status.Code(err), want)
					}
				})
			}
		}
	}
}
