package wardv1

import (
	"regexp"

	"github.com/luminyra/cask"
	"github.com/luminyra/veto"
	"github.com/luminyra/ward/internal/secret"
	"google.golang.org/protobuf/types/known/timestamppb"
)

var (
	tenantSlugRule = veto.Match(regexp.MustCompile(`^[a-z0-9](?:[a-z0-9-]{0,38}[a-z0-9])?$`))
	scopeNameRule  = veto.Match(regexp.MustCompile(`^[a-z][a-z0-9_]*(\.[a-z][a-z0-9_]*)+$`))
	pageSizeRule   = veto.Between(int32(0), int32(100))
)

func validateScopes(scopes []string) error {
	return veto.Each("scopes", scopes, scopeNameRule)
}

// orderByRule checks the same aliases the corresponding cask query uses.
// Keep the parser error private because it can contain the submitted value.
func orderByRule(sorts cask.Sorts) veto.Rule[string] {
	return func(value string) error {
		if sorts.Order(value).Err() != nil {
			return veto.Fail("INVALID_SORT", "must use supported sort fields")
		}
		return nil
	}
}

// Transport validation applies the same rules to native and HTTP requests.
func (r *LoginRequest) Validate() error {
	return veto.All(
		veto.Field("tenant", r.GetTenant(), veto.Required),
		veto.Field("email", r.GetEmail(), veto.Required),
		veto.Field("password", r.GetPassword(), veto.Required),
	)
}

// Refresh failures share the same authentication error, including malformed tokens.
func (*RefreshRequest) Validate() error { return nil }

// Logout accepts unknown and malformed tokens without disclosing whether they exist.
func (*LogoutRequest) Validate() error { return nil }

var (
	tenantSorts         = cask.Sorts{"created": "created_at", "slug": "slug", "name": "name"}
	userSorts           = cask.Sorts{"created": "created_at", "email": "email"}
	roleSorts           = cask.Sorts{"created": "created_at", "name": "name"}
	serviceAccountSorts = cask.Sorts{"created": "created_at", "name": "name"}
	sessionSorts        = cask.Sorts{"created": "created_at", "last_used": "last_used_at"}
	auditSorts          = cask.Sorts{"created": "created_at"}
)

func validateID(field, value string) error {
	return veto.Field(field, value, veto.Required, veto.UUID)
}

func validateOptionalTime(value *timestamppb.Timestamp) error {
	if value != nil && value.CheckValid() != nil {
		return veto.Fail("INVALID_TIME", "must be a valid timestamp")
	}
	return nil
}

func (*GetMeRequest) Validate() error { return nil }

func (r *ChangePasswordRequest) Validate() error {
	return veto.All(
		veto.Field("current_password", r.GetCurrentPassword(), veto.Required),
		secret.ValidatePassword("new_password", r.GetNewPassword(), ""),
	)
}

func (r *ListMySessionsRequest) Validate() error {
	return veto.All(
		veto.Field("page_size", r.GetPageSize(), pageSizeRule),
		veto.Field("order_by", r.GetOrderBy(), orderByRule(sessionSorts)),
	)
}

func (r *ListMySessionsRequest) Order() cask.Ordering {
	return sessionSorts.Order(r.GetOrderBy())
}

func (r *RevokeMySessionRequest) Validate() error {
	return validateID("id", r.GetId())
}

func (r *CreateTenantRequest) Validate() error {
	return veto.All(
		veto.Field("slug", r.GetSlug(), veto.Required, tenantSlugRule),
		veto.Field("name", r.GetName(), veto.Required),
	)
}

func (r *GetTenantRequest) Validate() error {
	return validateID("tenant_id", r.GetTenantId())
}

func (r *ListTenantsRequest) Validate() error {
	return veto.All(
		veto.Field("page_size", r.GetPageSize(), pageSizeRule),
		veto.Field("order_by", r.GetOrderBy(), orderByRule(tenantSorts)),
	)
}

func (r *ListTenantsRequest) Order() cask.Ordering {
	return tenantSorts.Order(r.GetOrderBy())
}

func (r *UpdateTenantRequest) Validate() error {
	return veto.All(
		validateID("tenant_id", r.GetTenantId()),
		veto.Field("name", r.Name, veto.Optional(veto.Required[string])),
	)
}

func (r *SuspendTenantRequest) Validate() error {
	return validateID("tenant_id", r.GetTenantId())
}

func (r *ResumeTenantRequest) Validate() error {
	return validateID("tenant_id", r.GetTenantId())
}

func (r *CreateUserRequest) Validate() error {
	return veto.All(
		validateID("tenant_id", r.GetTenantId()),
		veto.Field("email", r.GetEmail(), veto.Required, veto.Email),
		secret.ValidatePassword("password", r.GetPassword(), r.GetEmail()),
	)
}

func (r *GetUserRequest) Validate() error {
	return veto.All(
		validateID("tenant_id", r.GetTenantId()),
		validateID("id", r.GetId()),
	)
}

func (r *ListUsersRequest) Validate() error {
	return veto.All(
		validateID("tenant_id", r.GetTenantId()),
		veto.Field("page_size", r.GetPageSize(), pageSizeRule),
		veto.Field("order_by", r.GetOrderBy(), orderByRule(userSorts)),
	)
}

func (r *ListUsersRequest) Order() cask.Ordering {
	return userSorts.Order(r.GetOrderBy())
}

func (r *UpdateUserRequest) Validate() error {
	return veto.All(
		validateID("tenant_id", r.GetTenantId()),
		validateID("id", r.GetId()),
		veto.Field("email", r.Email, veto.Optional(veto.Required, veto.Email)),
	)
}

func (r *DisableUserRequest) Validate() error {
	return veto.All(
		validateID("tenant_id", r.GetTenantId()),
		validateID("id", r.GetId()),
	)
}

func (r *EnableUserRequest) Validate() error {
	return veto.All(
		validateID("tenant_id", r.GetTenantId()),
		validateID("id", r.GetId()),
	)
}

func (r *DeleteUserRequest) Validate() error {
	return veto.All(
		validateID("tenant_id", r.GetTenantId()),
		validateID("id", r.GetId()),
	)
}

func (r *ResetPasswordRequest) Validate() error {
	return veto.All(
		validateID("tenant_id", r.GetTenantId()),
		validateID("id", r.GetId()),
		secret.ValidatePassword("password", r.GetPassword(), ""),
	)
}

func (r *CreateRoleRequest) Validate() error {
	return veto.All(
		validateID("tenant_id", r.GetTenantId()),
		veto.Field("name", r.GetName(), veto.Required),
		validateScopes(r.GetScopes()),
	)
}

func (r *GetRoleRequest) Validate() error {
	return veto.All(
		validateID("tenant_id", r.GetTenantId()),
		validateID("id", r.GetId()),
	)
}

func (r *ListRolesRequest) Validate() error {
	return veto.All(
		validateID("tenant_id", r.GetTenantId()),
		veto.Field("page_size", r.GetPageSize(), pageSizeRule),
		veto.Field("order_by", r.GetOrderBy(), orderByRule(roleSorts)),
	)
}

func (r *ListRolesRequest) Order() cask.Ordering {
	return roleSorts.Order(r.GetOrderBy())
}

func (r *UpdateRoleRequest) Validate() error {
	return veto.All(
		validateID("tenant_id", r.GetTenantId()),
		validateID("id", r.GetId()),
		veto.Field("name", r.Name, veto.Optional(veto.Required[string])),
	)
}

func (r *DeleteRoleRequest) Validate() error {
	return veto.All(
		validateID("tenant_id", r.GetTenantId()),
		validateID("id", r.GetId()),
	)
}

func (r *AssignRoleRequest) Validate() error {
	return veto.All(
		validateID("tenant_id", r.GetTenantId()),
		validateID("user_id", r.GetUserId()),
		validateID("role_id", r.GetRoleId()),
	)
}

func (r *UnassignRoleRequest) Validate() error {
	return veto.All(
		validateID("tenant_id", r.GetTenantId()),
		validateID("user_id", r.GetUserId()),
		validateID("role_id", r.GetRoleId()),
	)
}

func (r *CreateServiceAccountRequest) Validate() error {
	return veto.All(
		validateID("tenant_id", r.GetTenantId()),
		veto.Field("name", r.GetName(), veto.Required),
		validateScopes(r.GetScopes()),
	)
}

func (r *GetServiceAccountRequest) Validate() error {
	return veto.All(
		validateID("tenant_id", r.GetTenantId()),
		validateID("id", r.GetId()),
	)
}

func (r *ListServiceAccountsRequest) Validate() error {
	return veto.All(
		validateID("tenant_id", r.GetTenantId()),
		veto.Field("page_size", r.GetPageSize(), pageSizeRule),
		veto.Field("order_by", r.GetOrderBy(), orderByRule(serviceAccountSorts)),
	)
}

func (r *ListServiceAccountsRequest) Order() cask.Ordering {
	return serviceAccountSorts.Order(r.GetOrderBy())
}

func (r *UpdateServiceAccountRequest) Validate() error {
	return veto.All(
		validateID("tenant_id", r.GetTenantId()),
		validateID("id", r.GetId()),
		veto.Field("name", r.Name, veto.Optional(veto.Required[string])),
	)
}

func (r *RotateSecretRequest) Validate() error {
	return veto.All(
		validateID("tenant_id", r.GetTenantId()),
		validateID("id", r.GetId()),
	)
}

func (r *DisableServiceAccountRequest) Validate() error {
	return veto.All(
		validateID("tenant_id", r.GetTenantId()),
		validateID("id", r.GetId()),
	)
}

func (r *DeleteServiceAccountRequest) Validate() error {
	return veto.All(
		validateID("tenant_id", r.GetTenantId()),
		validateID("id", r.GetId()),
	)
}

func (r *ListSessionsRequest) Validate() error {
	return veto.All(
		validateID("tenant_id", r.GetTenantId()),
		validateID("user_id", r.GetUserId()),
		veto.Field("page_size", r.GetPageSize(), pageSizeRule),
		veto.Field("order_by", r.GetOrderBy(), orderByRule(sessionSorts)),
	)
}

func (r *ListSessionsRequest) Order() cask.Ordering {
	return sessionSorts.Order(r.GetOrderBy())
}

func (r *RevokeSessionRequest) Validate() error {
	return veto.All(
		validateID("tenant_id", r.GetTenantId()),
		validateID("id", r.GetId()),
	)
}

func (r *RevokeUserSessionsRequest) Validate() error {
	return veto.All(
		validateID("tenant_id", r.GetTenantId()),
		validateID("user_id", r.GetUserId()),
	)
}

func (r *ListAuditEventsRequest) Validate() error {
	return veto.All(
		validateID("tenant_id", r.GetTenantId()),
		veto.When(r.GetActorId() != "", validateID("actor_id", r.GetActorId())),
		veto.Field("since", r.GetSince(), validateOptionalTime),
		veto.Field("until", r.GetUntil(), validateOptionalTime),
		veto.Field("page_size", r.GetPageSize(), pageSizeRule),
		veto.Field("order_by", r.GetOrderBy(), orderByRule(auditSorts)),
	)
}

func (r *ListAuditEventsRequest) Order() cask.Ordering {
	return auditSorts.Order(r.GetOrderBy())
}
