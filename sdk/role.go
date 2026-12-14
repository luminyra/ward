package ward

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"strings"

	"github.com/luminyra/seal"
)

// rolePrefix marks a scope of a method's access rule as a role in the app.
const rolePrefix = "role:"

// HasRole reports whether the user has any of roles in the app.
func (id Identity) HasRole(roles ...string) bool {
	return containsAny(id.Roles, roles)
}

// HasOrganizationRole reports whether the session speaks for the organization
// orgID and the user has any of roles in it. Pass the organization that owns
// what is being asked for, so that a role in one reaches nothing of another.
func (id Identity) HasOrganizationRole(orgID string, roles ...string) bool {
	return orgID != "" && id.OrganizationID == orgID && containsAny(id.OrganizationRoles, roles)
}

func containsAny(held, wanted []string) bool {
	return slices.ContainsFunc(wanted, func(role string) bool { return slices.Contains(held, role) })
}

// RequireRole returns middleware that lets a request through when its user has
// any of roles in the app, and answers 403 otherwise. The verifier's HTTP
// middleware goes around it: a request that was not verified gets 401.
func RequireRole(roles ...string) func(http.Handler) http.Handler {
	return guard(func(_ *http.Request, id Identity) bool { return id.HasRole(roles...) })
}

// RequireOrganizationRole is RequireRole for the roles in an organization:
// orgID names the one the request is about, such as by a wildcard of its path,
// and HasOrganizationRole decides.
func RequireOrganizationRole(orgID func(*http.Request) string, roles ...string) func(http.Handler) http.Handler {
	return guard(func(r *http.Request, id Identity) bool { return id.HasOrganizationRole(orgID(r), roles...) })
}

func guard(allowed func(*http.Request, Identity) bool) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			id, ok := FromContext(r.Context())
			switch {
			case !ok:
				w.Header().Set("WWW-Authenticate", "Bearer")
				http.Error(w, http.StatusText(http.StatusUnauthorized), http.StatusUnauthorized)
			case !allowed(r, id):
				http.Error(w, http.StatusText(http.StatusForbidden), http.StatusForbidden)
			default:
				next.ServeHTTP(w, r)
			}
		})
	}
}

// Authorize checks the scopes that a method's (trans.v1.access) option
// declares, for mw.Authorize of github.com/luminyra/trans/rpc/mw. A scope
// written "role:editor" asks that the user have the role editor in the app,
// and any other that the token grant it, as seal.RequireScopes does. The
// caller needs all of them. Roles in an organization depend on what is asked
// for, so check those in the method, with HasOrganizationRole.
func Authorize(ctx context.Context, scopes ...string) error {
	var granted, roles []string
	for _, scope := range scopes {
		if role, ok := strings.CutPrefix(scope, rolePrefix); ok {
			roles = append(roles, role)
		} else {
			granted = append(granted, scope)
		}
	}
	if err := seal.RequireScopes(ctx, granted...); err != nil {
		return err
	}
	id, _ := FromContext(ctx)
	for _, role := range roles {
		if !id.HasRole(role) {
			return fmt.Errorf("%w: missing role %q", seal.ErrForbidden, role)
		}
	}
	return nil
}
