// Package guard enforces tenant boundaries and scope grant limits.
package guard

import (
	"context"
	"slices"
	"strings"

	"github.com/luminyra/coll"
	"github.com/luminyra/seal"
	"github.com/luminyra/trans"
	"github.com/luminyra/veto"
	"github.com/luminyra/ward/internal/reasons"
	"google.golang.org/grpc"
)

var (
	tenantMismatch = reasons.New(trans.PermissionDenied, reasons.TenantMismatch, "Tenant access denied.", "ward: tenant mismatch")
	// ErrScopeEscalation reports that a caller cannot grant the requested scopes.
	ErrScopeEscalation = reasons.New(trans.PermissionDenied, reasons.ScopeEscalation, "Scope grant denied.", "ward: scope escalation")
)

// Tenant isolates RPCs carrying tenant_id after method authorization.
func Tenant(platformID string) grpc.UnaryServerInterceptor {
	return func(ctx context.Context, request any, _ *grpc.UnaryServerInfo, next grpc.UnaryHandler) (any, error) {
		if req, ok := request.(interface{ GetTenantId() string }); ok {
			token, ok := seal.FromContext(ctx)
			if !ok || token.Tenant == "" || token.Tenant != req.GetTenantId() &&
				(token.Tenant != platformID || !slices.Contains(token.Scopes, "ward.tenants.write")) {
				return nil, tenantMismatch
			}
		}
		return next(ctx, request)
	}
}

// Scopes checks Ward scopes before the caller assigns them to another account.
func Scopes(ctx context.Context, platform bool, requested []string) error {
	if err := veto.Each("scopes", requested, func(scope string) error {
		if !platform && strings.HasPrefix(scope, "ward.tenants.") {
			return veto.Fail("PLATFORM_SCOPE", "requires the platform tenant")
		}
		return nil
	}); err != nil {
		return err
	}
	claims, ok := seal.FromContext(ctx)
	if !ok {
		return ErrScopeEscalation
	}
	var managed []string
	for _, scope := range requested {
		if strings.HasPrefix(scope, "ward.") {
			managed = append(managed, scope)
		}
	}
	if len(coll.Difference(managed, claims.Scopes)) != 0 {
		return ErrScopeEscalation
	}
	return nil
}
