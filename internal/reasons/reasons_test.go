package reasons

import (
	"log/slog"
	"testing"

	"github.com/luminyra/trans"
)

func TestPublicReasons(t *testing.T) {
	for _, tc := range []struct {
		code   trans.Code
		attr   slog.Attr
		reason string
	}{
		{trans.Unauthenticated, InvalidCredentials, "INVALID_CREDENTIALS"},
		{trans.ResourceExhausted, LoginLocked, "LOGIN_LOCKED"},
		{trans.ResourceExhausted, RateLimited, "RATE_LIMITED"},
		{trans.PermissionDenied, TenantSuspended, "TENANT_SUSPENDED"},
		{trans.PermissionDenied, UserDisabled, "USER_DISABLED"},
		{trans.PermissionDenied, TenantMismatch, "TENANT_MISMATCH"},
		{trans.PermissionDenied, ScopeEscalation, "SCOPE_ESCALATION"},
		{trans.AlreadyExists, EmailTaken, "EMAIL_TAKEN"},
		{trans.AlreadyExists, SlugTaken, "SLUG_TAKEN"},
		{trans.AlreadyExists, RoleNameTaken, "ROLE_NAME_TAKEN"},
		{trans.FailedPrecondition, BuiltinRole, "BUILTIN_ROLE"},
		{trans.FailedPrecondition, LastAdmin, "LAST_ADMIN"},
		{trans.FailedPrecondition, ScopeLimitExceeded, "SCOPE_LIMIT_EXCEEDED"},
		{trans.InvalidArgument, InvalidSort, "INVALID_SORT"},
	} {
		err := New(tc.code, tc.attr, "public message", "internal diagnostic")
		p := trans.Public(err)
		if p.Code != tc.code || p.Domain != "ward.luminyra.dev" || p.Reason != tc.reason || p.Message != "public message" {
			t.Errorf("wrong public problem for %s", tc.reason)
		}
	}
}
