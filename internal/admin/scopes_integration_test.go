//go:build integration

package admin

import (
	"context"
	"errors"
	"testing"
	"time"
	"uuid"

	"github.com/luminyra/cask"
	"github.com/luminyra/seal"
	wardv1 "github.com/luminyra/ward/api/ward/v1"
	"github.com/luminyra/ward/internal/auth"
	"github.com/luminyra/ward/internal/config"
	"github.com/luminyra/ward/internal/guard"
	"github.com/luminyra/ward/internal/secret"
	"github.com/luminyra/ward/internal/store"
)

func TestRoleAssignments(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Microsecond)
	st := openStore(t, now)
	ctx := t.Context()
	tenant := store.Tenant{ID: uuid.NewV7(), Slug: "platform", Name: "Platform", Status: store.Active}
	other := store.Tenant{ID: uuid.NewV7(), Slug: "other", Name: "Other", Status: store.Active}
	for _, row := range []*store.Tenant{&tenant, &other} {
		if err := st.Tenants.Insert(ctx, row); err != nil {
			t.Fatal("cannot insert the tenant fixture")
		}
	}
	owner := store.User{ID: uuid.NewV7(), TenantID: tenant.ID, Email: "admin@example.test", Status: store.Active, PasswordChangedAt: now}
	member := store.User{ID: uuid.NewV7(), TenantID: tenant.ID, Email: "member@example.test", Status: store.Active, PasswordChangedAt: now}
	for _, row := range []*store.User{&owner, &member} {
		if err := st.Users.Insert(ctx, row); err != nil {
			t.Fatal("cannot insert the user fixture")
		}
	}
	adminRole, outside := uuid.NewV7(), uuid.NewV7()
	for _, pair := range []struct{ role, tenant uuid.UUID }{{adminRole, tenant.ID}, {outside, other.ID}} {
		if _, err := st.DB.Exec(ctx, `
			INSERT INTO roles (id, tenant_id, name, description, scopes, builtin, created_at, updated_at, version)
			VALUES (@role, @tenant, 'platform-admin', '', ARRAY['ward.users.write'], TRUE, @now, @now, 1)
		`, cask.Args{"role": pair.role, "tenant": pair.tenant, "now": now}); err != nil {
			t.Fatal("cannot insert the role fixture")
		}
	}
	if err := st.UserRoles.Insert(ctx, &store.UserRole{UserID: owner.ID, RoleID: adminRole}); err != nil {
		t.Fatal("cannot seed the existing administrator")
	}
	events := make(map[string]int)
	svc := New(st, nil, func() time.Time { return now }, func(ctx context.Context, event store.AuditEvent) error {
		if st.DB.TxOf(ctx) == nil {
			return errors.New("audit outside role transaction")
		}
		events[event.Action]++
		return nil
	}).Roles
	request := &wardv1.AssignRoleRequest{TenantId: tenant.ID.String(), UserId: member.ID.String(), RoleId: adminRole.String()}
	limited := seal.WithClaims(ctx, &seal.Claims{Subject: owner.ID.String(), Tenant: tenant.ID.String(), Scopes: []string{"ward.roles.write"}})
	if _, err := svc.AssignRole(limited, request); !errors.Is(err, guard.ErrScopeEscalation) {
		t.Fatal("assignment did not reject an unheld scope")
	}
	allowed := seal.WithClaims(ctx, &seal.Claims{Subject: owner.ID.String(), Tenant: tenant.ID.String(), Scopes: []string{"ward.roles.write", "ward.users.write"}})
	request.RoleId = outside.String()
	if _, err := svc.AssignRole(allowed, request); !errors.Is(err, notFound) {
		t.Fatal("assignment permitted a role from a different tenant")
	}
	request.RoleId = adminRole.String()
	remove := &wardv1.UnassignRoleRequest{TenantId: tenant.ID.String(), UserId: owner.ID.String(), RoleId: adminRole.String()}
	if _, err := svc.UnassignRole(allowed, remove); !errors.Is(err, lastAdmin) {
		t.Fatal("removal permitted revoking the last active administrator")
	}
	if _, err := st.UserRoles.Get(ctx, owner.ID, adminRole); err != nil {
		t.Fatal("rejected role removal did not roll back")
	}
	for range 2 {
		if _, err := svc.AssignRole(allowed, request); err != nil {
			t.Fatal("authorized assignment was not idempotent")
		}
	}
	for range 2 {
		if _, err := svc.UnassignRole(allowed, remove); err != nil {
			t.Fatal("authorized removal was not idempotent")
		}
	}
	if events["role.assigned"] != 1 || events["role.unassigned"] != 1 {
		t.Fatal("expected one audit event per changed assignment")
	}
}

func TestServiceSecretRotation(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Microsecond)
	st := openStore(t, now)
	ctx := t.Context()
	tenant := store.Tenant{ID: uuid.NewV7(), Slug: "service", Name: "Service", Status: store.Active}
	if err := st.Tenants.Insert(ctx, &tenant); err != nil {
		t.Fatal("cannot insert the tenant fixture")
	}
	accountID := uuid.NewV7()
	clientID, oldSecret := secret.NewClientID(), secret.NewClientSecret()
	initialHash := secret.Digest(oldSecret)
	if _, err := st.DB.Exec(ctx, `
		INSERT INTO service_accounts (id, tenant_id, client_id, name, secret_hash, scopes, status, created_at, updated_at, version)
		VALUES (@id, @tenant, @client_id, 'Test', @hash, ARRAY['orders.read'], 'active', @now, @now, 1)
	`, cask.Args{"id": accountID, "tenant": tenant.ID, "client_id": clientID, "hash": initialHash[:], "now": now}); err != nil {
		t.Fatal("cannot insert the client fixture")
	}
	failAudit := true
	rotationEvents := 0
	clock := func() time.Time { return now }
	svc := New(st, nil, clock, func(ctx context.Context, event store.AuditEvent) error {
		if failAudit || st.DB.TxOf(ctx) == nil {
			return errors.New("injected audit failure")
		}
		if event.Action == "service_account.secret_rotated" {
			rotationEvents++
		}
		return nil
	}).ServiceAccounts
	request := &wardv1.RotateSecretRequest{TenantId: tenant.ID.String(), Id: accountID.String()}
	if result, err := svc.RotateSecret(ctx, request); result != nil || !errors.Is(err, operationFailed) {
		t.Fatal("failed rotation returned a credential")
	}
	before, err := st.ClientByID(ctx, clientID)
	if err != nil || !secret.Matches(oldSecret, before.SecretHash) || before.PreviousExpiresAt != nil {
		t.Fatal("audit failure did not roll back secret rotation")
	}
	failAudit = false
	rotation, err := svc.RotateSecret(ctx, request)
	if err != nil || rotation.GetClientSecret() == "" || rotationEvents != 1 {
		t.Fatal("rotation did not commit a replacement and an audit event")
	}
	after, err := st.ClientByID(ctx, clientID)
	if err != nil || !secret.Matches(rotation.GetClientSecret(), after.SecretHash) ||
		!secret.Matches(oldSecret, after.PreviousSecretHash) || after.PreviousExpiresAt == nil ||
		!after.PreviousExpiresAt.Equal(now.Add(24*time.Hour)) {
		t.Fatal("rotation did not persist the expected grace window")
	}
	authn := auth.New(st, nil, nil, config.Config{AccessTTL: time.Minute}, clock, func(context.Context, seal.Token) (string, error) {
		return "fixture-signed-token", nil
	}, nil)
	for _, credential := range []string{oldSecret, rotation.GetClientSecret()} {
		if _, err := authn.ClientCredentials(ctx, clientID, credential, []string{"orders.read"}); err != nil {
			t.Fatal("a current secret or an unexpired previous secret failed authentication")
		}
	}
	now = now.Add(24 * time.Hour)
	if _, err := authn.ClientCredentials(ctx, clientID, oldSecret, nil); !errors.Is(err, auth.ErrInvalidClient) {
		t.Fatal("previous secret remained valid at expiration")
	}
	request.TenantId = uuid.NewV7().String()
	if result, err := svc.RotateSecret(ctx, request); result != nil || !errors.Is(err, notFound) {
		t.Fatal("rotation accessed an account in a different tenant")
	}
}
