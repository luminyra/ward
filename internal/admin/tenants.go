package admin

import (
	"context"
	"uuid"

	"github.com/luminyra/fp"
	wardv1 "github.com/luminyra/ward/api/ward/v1"
	"github.com/luminyra/ward/internal/store"
	"google.golang.org/protobuf/types/known/timestamppb"
)

type Tenants struct {
	wardv1.UnimplementedTenantServiceServer
	*dependencies
}

func (s *Tenants) GetTenant(ctx context.Context, req *wardv1.GetTenantRequest) (*wardv1.Tenant, error) {
	row, err := s.store.Tenants.Get(ctx, validatedID(req.GetTenantId()))
	if err != nil {
		return nil, publicError(err)
	}
	return tenantMessage(row), nil
}

func (s *Tenants) ListTenants(ctx context.Context, req *wardv1.ListTenantsRequest) (*wardv1.ListTenantsResponse, error) {
	page, err := store.Page(ctx, s.store.Tenants, nil, req.Order(), req.GetPageSize(), req.GetPageToken())
	if err != nil {
		return nil, publicError(err)
	}
	out := &wardv1.ListTenantsResponse{NextPageToken: page.Next, Tenants: make([]*wardv1.Tenant, 0, len(page.Items))}
	for _, row := range page.Items {
		out.Tenants = append(out.Tenants, tenantMessage(row))
	}
	return out, nil
}

func tenantMessage(row store.Tenant) *wardv1.Tenant {
	return &wardv1.Tenant{
		Id: row.ID.String(), Slug: row.Slug, Name: row.Name, Status: row.Status, Version: row.Version,
		CreatedAt: timestamppb.New(row.CreatedAt), UpdatedAt: timestamppb.New(row.UpdatedAt),
	}
}

func (s *Tenants) UpdateTenant(ctx context.Context, req *wardv1.UpdateTenantRequest) (*wardv1.Tenant, error) {
	return s.change(ctx, validatedID(req.GetTenantId()), "tenant.updated", func(row *store.Tenant) []any {
		if name, ok := fp.OptionFromPointer(req.Name).Get(); ok {
			row.Name = name
			return []any{&row.Name}
		}
		return nil
	})
}

func (s *Tenants) SuspendTenant(ctx context.Context, req *wardv1.SuspendTenantRequest) (*wardv1.Tenant, error) {
	return s.change(ctx, validatedID(req.GetTenantId()), "tenant.suspended", tenantStatus(store.Suspended))
}

func (s *Tenants) ResumeTenant(ctx context.Context, req *wardv1.ResumeTenantRequest) (*wardv1.Tenant, error) {
	return s.change(ctx, validatedID(req.GetTenantId()), "tenant.resumed", tenantStatus(store.Active))
}

func tenantStatus(status string) func(*store.Tenant) []any {
	return func(row *store.Tenant) []any {
		if row.Status == status {
			return nil
		}
		row.Status = status
		return []any{&row.Status}
	}
}

func (s *Tenants) change(ctx context.Context, id uuid.UUID, action string, fields func(*store.Tenant) []any) (*wardv1.Tenant, error) {
	var row store.Tenant
	err := s.store.DB.Tx(ctx, func(ctx context.Context) error {
		var err error
		row, err = s.store.LockTenant(ctx, id)
		if err != nil {
			return err
		}
		changed := fields(&row)
		if len(changed) == 0 {
			return nil
		}
		if err := s.store.Tenants.Update(ctx, &row, changed...); err != nil {
			return err
		}
		return s.event(ctx, id, id, action, "tenant")
	})
	if err != nil {
		return nil, publicError(err)
	}
	return tenantMessage(row), nil
}
