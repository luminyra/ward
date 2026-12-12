package admin

import (
	"context"
	"errors"
	"uuid"

	"github.com/luminyra/cask"
	wardv1 "github.com/luminyra/ward/api/ward/v1"
	"github.com/luminyra/ward/internal/guard"
	"github.com/luminyra/ward/internal/store"
	"google.golang.org/protobuf/types/known/emptypb"
)

type Roles struct {
	wardv1.UnimplementedRoleServiceServer
	*dependencies
}

func (s *Roles) AssignRole(ctx context.Context, req *wardv1.AssignRoleRequest) (*emptypb.Empty, error) {
	tenantID, userID, roleID := validatedID(req.GetTenantId()), validatedID(req.GetUserId()), validatedID(req.GetRoleId())
	err := s.store.DB.Tx(ctx, func(ctx context.Context) error {
		tenant, err := s.lockAssignment(ctx, tenantID, userID, roleID)
		if err != nil {
			return err
		}
		scopes, err := s.store.DB.List[string](ctx, `SELECT unnest(scopes) FROM roles WHERE id = @role`, cask.Args{"role": roleID})
		if err != nil {
			return err
		}
		if err := guard.Scopes(ctx, tenant.Slug == "platform", scopes); err != nil {
			return err
		}

		filter := cask.Args{"user_id": userID, "role_id": roleID}
		exists, err := s.store.UserRoles.Exists(ctx, filter)
		if err != nil || exists {
			return err
		}
		if err := s.store.UserRoles.Insert(ctx, &store.UserRole{UserID: userID, RoleID: roleID}); err != nil {
			return err
		}
		return s.event(ctx, tenantID, userID, "role.assigned", "user")
	})
	if err != nil {
		return nil, publicError(err)
	}
	return &emptypb.Empty{}, nil
}

func (s *Roles) UnassignRole(ctx context.Context, req *wardv1.UnassignRoleRequest) (*emptypb.Empty, error) {
	tenantID, userID, roleID := validatedID(req.GetTenantId()), validatedID(req.GetUserId()), validatedID(req.GetRoleId())
	err := s.store.DB.Tx(ctx, func(ctx context.Context) error {
		tenant, err := s.lockAssignment(ctx, tenantID, userID, roleID)
		if err != nil {
			return err
		}
		err = s.store.UserRoles.Delete(ctx, userID, roleID)
		switch {
		case errors.Is(err, cask.ErrNotFound):
			return nil
		case err != nil:
			return err
		}
		if err := s.requireAdmin(ctx, tenant, uuid.UUID{}); err != nil {
			return err
		}
		return s.event(ctx, tenantID, userID, "role.unassigned", "user")
	})
	if err != nil {
		return nil, publicError(err)
	}
	return &emptypb.Empty{}, nil
}

// Lock the tenant first so a role removal and a user deactivation cannot
// independently remove the only two administrators.
func (s *Roles) lockAssignment(ctx context.Context, tenantID, userID, roleID uuid.UUID) (store.Tenant, error) {
	tenant, err := s.store.LockTenant(ctx, tenantID)
	if err != nil {
		return store.Tenant{}, err
	}
	if _, err := s.store.LockUser(ctx, tenantID, userID); err != nil {
		return store.Tenant{}, err
	}
	_, err = s.store.DB.Get[uuid.UUID](ctx, `
		SELECT id FROM roles WHERE id = @role AND tenant_id = @tenant FOR UPDATE
	`, cask.Args{"role": roleID, "tenant": tenantID})
	return tenant, err
}
