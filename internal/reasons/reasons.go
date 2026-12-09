// Package reasons defines the public machine-readable reasons for ward errors.
package reasons

import (
	"log/slog"

	"github.com/luminyra/errs"
	"github.com/luminyra/trans"
)

const domain = "ward.luminyra.dev"

var (
	InvalidCredentials = trans.Reason(domain, "INVALID_CREDENTIALS")
	LoginLocked        = trans.Reason(domain, "LOGIN_LOCKED")
	RateLimited        = trans.Reason(domain, "RATE_LIMITED")
	TenantSuspended    = trans.Reason(domain, "TENANT_SUSPENDED")
	UserDisabled       = trans.Reason(domain, "USER_DISABLED")
	TenantMismatch     = trans.Reason(domain, "TENANT_MISMATCH")
	ScopeEscalation    = trans.Reason(domain, "SCOPE_ESCALATION")
	EmailTaken         = trans.Reason(domain, "EMAIL_TAKEN")
	SlugTaken          = trans.Reason(domain, "SLUG_TAKEN")
	RoleNameTaken      = trans.Reason(domain, "ROLE_NAME_TAKEN")
	BuiltinRole        = trans.Reason(domain, "BUILTIN_ROLE")
	LastAdmin          = trans.Reason(domain, "LAST_ADMIN")
	ScopeLimitExceeded = trans.Reason(domain, "SCOPE_LIMIT_EXCEEDED")
	InvalidSort        = trans.Reason(domain, "INVALID_SORT")
)

// New constructs a transport error with a public message and machine reason.
// Use fixed diagnostic and public messages that omit request values.
func New(code trans.Code, reason slog.Attr, public, diagnostic string) error {
	return errs.New(diagnostic, trans.Status(code), errs.Public.Attr(public), reason)
}
