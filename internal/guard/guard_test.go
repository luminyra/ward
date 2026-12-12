package guard

import (
	"context"
	"errors"
	"testing"

	"github.com/luminyra/seal"
	"github.com/luminyra/veto"
)

type tenantRequest string

func (r tenantRequest) GetTenantId() string { return string(r) }

func TestTenant(t *testing.T) {
	intercept := Tenant("platform")
	for _, tt := range []struct {
		name    string
		request any
		claims  *seal.Claims
		allowed bool
	}{
		{"public request", struct{}{}, nil, true},
		{"same tenant", tenantRequest("alpha"), &seal.Claims{Tenant: "alpha"}, true},
		{"different tenant", tenantRequest("alpha"), &seal.Claims{Tenant: "beta"}, false},
		{"platform writer", tenantRequest("alpha"), &seal.Claims{Tenant: "platform", Scopes: []string{"ward.tenants.write"}}, true},
		{"platform reader", tenantRequest("alpha"), &seal.Claims{Tenant: "platform", Scopes: []string{"ward.tenants.read"}}, false},
		{"nonplatform writer", tenantRequest("alpha"), &seal.Claims{Tenant: "beta", Scopes: []string{"ward.tenants.write"}}, false},
		{"no claim", tenantRequest("alpha"), nil, false},
		{"no tenant", tenantRequest("alpha"), &seal.Claims{}, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			ctx := t.Context()
			if tt.claims != nil {
				ctx = seal.WithClaims(ctx, tt.claims)
			}
			called := false
			_, err := intercept(ctx, tt.request, nil, func(context.Context, any) (any, error) {
				called = true
				return nil, nil
			})
			if called != tt.allowed || (tt.allowed && err != nil) || (!tt.allowed && !errors.Is(err, tenantMismatch)) {
				t.Fatal("tenant isolation did not match the request policy")
			}
		})
	}
}

func TestScopes(t *testing.T) {
	ctx := seal.WithClaims(t.Context(), &seal.Claims{Scopes: []string{"ward.roles.write"}})
	if err := Scopes(ctx, false, []string{"ward.roles.write", "orders.read"}); err != nil {
		t.Fatal("valid grant was denied")
	}
	if !errors.Is(Scopes(ctx, false, []string{"ward.users.write"}), ErrScopeEscalation) {
		t.Fatal("granting an unheld Ward scope was allowed")
	}
	if !errors.Is(Scopes(t.Context(), false, nil), ErrScopeEscalation) {
		t.Fatal("anonymous caller was granted role changes")
	}
	if _, ok := errors.AsType[*veto.Error](Scopes(ctx, false, []string{"ward.tenants.read"})); !ok {
		t.Fatal("tenant was allowed to assign a platform scope")
	}
	platform := seal.WithClaims(t.Context(), &seal.Claims{Scopes: []string{"ward.tenants.read"}})
	if err := Scopes(platform, true, []string{"ward.tenants.read"}); err != nil {
		t.Fatal("platform scope was denied in its own tenant")
	}
}
