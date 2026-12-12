package admin

import (
	"context"
	"errors"
	"uuid"

	"github.com/luminyra/cask"
	"github.com/luminyra/fp"
	wardv1 "github.com/luminyra/ward/api/ward/v1"
	"github.com/luminyra/ward/internal/secret"
	"github.com/luminyra/ward/internal/store"
	"google.golang.org/protobuf/types/known/emptypb"
	"google.golang.org/protobuf/types/known/timestamppb"
)

type Users struct {
	wardv1.UnimplementedUserServiceServer
	*dependencies
}

func (s *Users) CreateUser(ctx context.Context, req *wardv1.CreateUserRequest) (*wardv1.User, error) {
	tenant := validatedID(req.GetTenantId())
	hash, err := s.passwords.Hash(ctx, req.GetPassword())
	if err != nil {
		return nil, operationFailed
	}
	row := store.User{
		ID: uuid.NewV7(), TenantID: tenant, Email: req.GetEmail(), DisplayName: req.GetDisplayName(),
		Status: store.Active, PasswordHash: hash, PasswordChangedAt: s.now(), MustChangePassword: true,
	}
	if err := s.store.DB.Tx(ctx, func(ctx context.Context) error {
		if _, err := s.store.LockTenant(ctx, tenant); err != nil {
			return err
		}
		if err := s.store.Users.Insert(ctx, &row); err != nil {
			if errors.Is(err, cask.ErrConflict) {
				return emailTaken
			}
			return err
		}
		return s.event(ctx, tenant, row.ID, "user.created", "user")
	}); err != nil {
		return nil, publicError(err)
	}
	return userMessage(row), nil
}

func userMessage(row store.User) *wardv1.User {
	return &wardv1.User{
		Id: row.ID.String(), TenantId: row.TenantID.String(), Email: row.Email, DisplayName: row.DisplayName,
		Status: row.Status, MustChangePassword: row.MustChangePassword, Version: row.Version,
		CreatedAt: timestamppb.New(row.CreatedAt), UpdatedAt: timestamppb.New(row.UpdatedAt),
	}
}

func (s *Users) GetUser(ctx context.Context, req *wardv1.GetUserRequest) (*wardv1.User, error) {
	row, err := s.store.Users.Get(ctx, validatedID(req.GetId()))
	if err != nil {
		return nil, publicError(err)
	}
	if row.TenantID != validatedID(req.GetTenantId()) {
		return nil, notFound
	}
	return userMessage(row), nil
}

func (s *Users) ListUsers(ctx context.Context, req *wardv1.ListUsersRequest) (*wardv1.ListUsersResponse, error) {
	page, err := store.Page(ctx, s.store.Users, cask.Args{"tenant_id": validatedID(req.GetTenantId())},
		req.Order(), req.GetPageSize(), req.GetPageToken())
	if err != nil {
		return nil, publicError(err)
	}
	out := &wardv1.ListUsersResponse{Users: make([]*wardv1.User, 0, len(page.Items)), NextPageToken: page.Next}
	for _, row := range page.Items {
		out.Users = append(out.Users, userMessage(row))
	}
	return out, nil
}

func (s *Users) UpdateUser(ctx context.Context, req *wardv1.UpdateUserRequest) (*wardv1.User, error) {
	return s.change(ctx, validatedID(req.GetTenantId()), validatedID(req.GetId()), "user.updated",
		func(ctx context.Context, _ store.Tenant, row *store.User) (bool, error) {
			fields := make([]any, 0, 2)
			if email, ok := fp.OptionFromPointer(req.Email).Get(); ok {
				row.Email = email
				fields = append(fields, &row.Email)
			}
			if name, ok := fp.OptionFromPointer(req.DisplayName).Get(); ok {
				row.DisplayName = name
				fields = append(fields, &row.DisplayName)
			}
			if len(fields) == 0 {
				return false, nil
			}
			err := s.store.Users.Update(ctx, row, fields...)
			if errors.Is(err, cask.ErrConflict) {
				return false, emailTaken
			}
			return err == nil, err
		})
}

func (s *Users) DisableUser(ctx context.Context, req *wardv1.DisableUserRequest) (*wardv1.User, error) {
	return s.change(ctx, validatedID(req.GetTenantId()), validatedID(req.GetId()), "user.disabled",
		func(ctx context.Context, tenant store.Tenant, row *store.User) (bool, error) {
			if row.Status == store.Disabled {
				return false, nil
			}
			if err := s.requireAdmin(ctx, tenant, row.ID); err != nil {
				return false, err
			}
			row.Status = store.Disabled
			if err := s.store.Users.Update(ctx, row, &row.Status); err != nil {
				return false, err
			}
			return true, s.store.RevokeUserSessions(ctx, row.ID, nil, s.now(), "user_disabled")
		})
}

func (s *Users) EnableUser(ctx context.Context, req *wardv1.EnableUserRequest) (*wardv1.User, error) {
	return s.change(ctx, validatedID(req.GetTenantId()), validatedID(req.GetId()), "user.enabled",
		func(ctx context.Context, _ store.Tenant, row *store.User) (bool, error) {
			if row.Status == store.Active {
				return false, nil
			}
			row.Status = store.Active
			return true, s.store.Users.Update(ctx, row, &row.Status)
		})
}

func (s *Users) DeleteUser(ctx context.Context, req *wardv1.DeleteUserRequest) (*emptypb.Empty, error) {
	_, err := s.change(ctx, validatedID(req.GetTenantId()), validatedID(req.GetId()), "user.deleted",
		func(ctx context.Context, tenant store.Tenant, row *store.User) (bool, error) {
			if err := s.requireAdmin(ctx, tenant, row.ID); err != nil {
				return false, err
			}
			return true, s.store.Users.Delete(ctx, row.ID)
		})
	if err != nil {
		return nil, err
	}
	return &emptypb.Empty{}, nil
}

func (s *Users) ResetPassword(ctx context.Context, req *wardv1.ResetPasswordRequest) (*emptypb.Empty, error) {
	_, err := s.change(ctx, validatedID(req.GetTenantId()), validatedID(req.GetId()), "password.reset",
		func(ctx context.Context, _ store.Tenant, row *store.User) (bool, error) {
			if err := secret.ValidatePassword("password", req.GetPassword(), row.Email); err != nil {
				return false, err
			}
			hash, err := s.passwords.Hash(ctx, req.GetPassword())
			if err != nil {
				return false, err
			}
			now := s.now()
			row.PasswordHash, row.PasswordChangedAt, row.MustChangePassword = hash, now, true
			if err := s.store.Users.Update(ctx, row, &row.PasswordHash, &row.PasswordChangedAt, &row.MustChangePassword); err != nil {
				return false, err
			}
			return true, s.store.RevokeUserSessions(ctx, row.ID, nil, now, "password_changed")
		})
	if err != nil {
		return nil, err
	}
	return &emptypb.Empty{}, nil
}

func (s *Users) change(ctx context.Context, tenantID, id uuid.UUID, action string,
	mutate func(context.Context, store.Tenant, *store.User) (bool, error)) (*wardv1.User, error) {
	var row store.User
	err := s.store.DB.Tx(ctx, func(ctx context.Context) error {
		tenant, err := s.store.LockTenant(ctx, tenantID)
		if err != nil {
			return err
		}
		row, err = s.store.LockUser(ctx, tenantID, id)
		if err != nil {
			return err
		}
		changed, err := mutate(ctx, tenant, &row)
		if err == nil && changed {
			return s.event(ctx, tenantID, id, action, "user")
		}
		return err
	})
	if err != nil {
		return nil, publicError(err)
	}
	return userMessage(row), nil
}

func (d *dependencies) requireAdmin(ctx context.Context, tenant store.Tenant, except uuid.UUID) error {
	role := "admin"
	if tenant.Slug == "platform" {
		role = "platform-admin"
	}
	exists, err := d.store.DB.Get[bool](ctx, `
		SELECT EXISTS (
			SELECT 1 FROM users AS u JOIN user_roles AS ur ON ur.user_id = u.id
			JOIN roles AS r ON r.id = ur.role_id
			WHERE u.tenant_id = @tenant AND r.tenant_id = @tenant AND u.id <> @except
			  AND r.name = @role AND r.builtin AND u.status = 'active'
		)
	`, cask.Args{"tenant": tenant.ID, "role": role, "except": except})
	if err == nil && !exists {
		return lastAdmin
	}
	return err
}
