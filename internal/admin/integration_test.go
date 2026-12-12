//go:build integration

package admin

import (
	"context"
	"database/sql"
	"encoding/json"
	"encoding/json/jsontext"
	"errors"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"
	"uuid"

	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/luminyra/cask"
	"github.com/luminyra/seal"
	wardv1 "github.com/luminyra/ward/api/ward/v1"
	"github.com/luminyra/ward/internal/secret"
	"github.com/luminyra/ward/internal/store"
	"github.com/luminyra/ward/migrations"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"
)

func TestManagementServices(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Microsecond)
	st := openStore(t, now)
	tenant := store.Tenant{ID: uuid.NewV7(), Slug: "platform", Name: "Platform", Status: store.Active}
	other := store.Tenant{ID: uuid.NewV7(), Slug: "other", Name: "Other", Status: store.Active}
	for _, row := range []*store.Tenant{&tenant, &other} {
		if err := st.Tenants.Insert(t.Context(), row); err != nil {
			t.Fatal("cannot seed the tenant fixture")
		}
	}
	tenantID, otherID := tenant.ID.String(), other.ID.String()
	ctx := seal.WithClaims(t.Context(), &seal.Claims{
		Subject: uuid.NewV7().String(), Tenant: tenantID,
		Raw: map[string]json.RawMessage{"kind": json.RawMessage(`"user"`)},
	})
	record := func(ctx context.Context, event store.AuditEvent) error {
		if st.DB.TxOf(ctx) == nil {
			return errors.New("audit outside management transaction")
		}
		event.ID = uuid.NewV7()
		event.Detail = cask.JSON[jsontext.Value]{V: jsontext.Value(`{}`)}
		return st.Audit.Insert(ctx, &event)
	}
	s := New(st, secret.NewPasswords(), func() time.Time { return now }, record)
	list, err := s.Tenants.ListTenants(ctx, &wardv1.ListTenantsRequest{OrderBy: "created", PageSize: 1})
	if err != nil || len(list.GetTenants()) != 1 || list.GetNextPageToken() == "" {
		t.Fatal("tenant cursor did not paginate")
	}
	if _, err := s.Tenants.GetTenant(ctx, &wardv1.GetTenantRequest{TenantId: tenantID}); err != nil {
		t.Fatal("known tenant did not resolve")
	}
	if _, err := s.Tenants.GetTenant(ctx, &wardv1.GetTenantRequest{TenantId: uuid.NewV7().String()}); !errors.Is(err, notFound) {
		t.Fatal("unknown tenant was not reported as missing")
	}
	if got, err := s.Tenants.UpdateTenant(ctx, &wardv1.UpdateTenantRequest{TenantId: tenantID, Name: proto.String("Renamed")}); err != nil || got.GetName() != "Renamed" {
		t.Fatal("tenant patch did not apply the selected field")
	}
	if _, err := s.Tenants.UpdateTenant(ctx, &wardv1.UpdateTenantRequest{TenantId: tenantID}); err != nil {
		t.Fatal("empty tenant patch failed")
	}
	for range 2 {
		got, err := s.Tenants.SuspendTenant(ctx, &wardv1.SuspendTenantRequest{TenantId: tenantID})
		if err != nil || got.GetStatus() != store.Suspended {
			t.Fatal("tenant suspension was not idempotent")
		}
	}
	if got, err := s.Tenants.ResumeTenant(ctx, &wardv1.ResumeTenantRequest{TenantId: tenantID}); err != nil || got.GetStatus() != store.Active {
		t.Fatal("tenant did not resume")
	}
	const password = "synthetic-initial-password"
	create := func(email string) *wardv1.User {
		t.Helper()
		user, err := s.Users.CreateUser(ctx, &wardv1.CreateUserRequest{TenantId: tenantID, Email: email, Password: password})
		if err != nil || !user.GetMustChangePassword() {
			t.Fatal("initial password did not require a change")
		}
		return user
	}
	owner := create("owner@ward.test")
	member := create("member@ward.test")
	if _, err := s.Users.CreateUser(ctx, &wardv1.CreateUserRequest{TenantId: tenantID, Email: "OWNER@ward.test", Password: password}); !errors.Is(err, emailTaken) {
		t.Fatal("user email conflict was not matched case insensitively")
	}
	if _, err := s.Users.GetUser(ctx, &wardv1.GetUserRequest{TenantId: otherID, Id: member.GetId()}); !errors.Is(err, notFound) {
		t.Fatal("another tenant's user was returned")
	}
	if _, err := s.Users.GetUser(ctx, &wardv1.GetUserRequest{TenantId: tenantID, Id: member.GetId()}); err != nil {
		t.Fatal("user lookup failed")
	}
	users, err := s.Users.ListUsers(ctx, &wardv1.ListUsersRequest{TenantId: otherID})
	if err != nil || len(users.GetUsers()) != 0 {
		t.Fatal("user listing crossed tenant boundary")
	}
	users, err = s.Users.ListUsers(ctx, &wardv1.ListUsersRequest{TenantId: tenantID, OrderBy: "email"})
	if err != nil || len(users.GetUsers()) != 2 {
		t.Fatal("user listing did not return tenant members")
	}
	patch := &wardv1.UpdateUserRequest{TenantId: tenantID, Id: member.GetId(), DisplayName: proto.String("Member")}
	if got, err := s.Users.UpdateUser(ctx, patch); err != nil || got.GetDisplayName() != "Member" {
		t.Fatal("user patch did not apply selected fields")
	}
	patch.Email = proto.String("owner@ward.test")
	if _, err := s.Users.UpdateUser(ctx, patch); !errors.Is(err, emailTaken) {
		t.Fatal("user update did not surface email conflict")
	}
	patch.Email, patch.DisplayName = nil, nil
	if _, err := s.Users.UpdateUser(ctx, patch); err != nil {
		t.Fatal("empty user patch failed")
	}
	seedAdminRole(t, st, tenant.ID, validatedID(owner.GetId()), now)
	if _, err := s.Users.DisableUser(ctx, &wardv1.DisableUserRequest{TenantId: tenantID, Id: owner.GetId()}); !errors.Is(err, lastAdmin) {
		t.Fatal("last platform administrator was disabled")
	}
	if _, err := s.Users.DeleteUser(ctx, &wardv1.DeleteUserRequest{TenantId: tenantID, Id: owner.GetId()}); !errors.Is(err, lastAdmin) {
		t.Fatal("last platform administrator was deleted")
	}
	session := store.Session{
		ID: uuid.NewV7(), TenantID: tenant.ID, UserID: validatedID(member.GetId()),
		LastUsedAt: now, IdleExpiresAt: now.Add(time.Hour), ExpiresAt: now.Add(time.Hour),
	}
	ip := "127.0.0.1"
	session.IP = &ip
	if err := st.Sessions.Insert(ctx, &session); err != nil {
		t.Fatal("cannot create the session fixture")
	}
	target := &wardv1.RevokeSessionRequest{TenantId: otherID, Id: session.ID.String()}
	if _, err := s.Sessions.RevokeSession(ctx, target); !errors.Is(err, notFound) {
		t.Fatal("admin revoked an unrelated tenant's session")
	}
	target.TenantId = tenantID
	for range 2 {
		if _, err := s.Sessions.RevokeSession(ctx, target); err != nil {
			t.Fatal("admin session revocation was not idempotent")
		}
	}
	result, err := s.Sessions.ListSessions(ctx, &wardv1.ListSessionsRequest{TenantId: tenantID, UserId: member.GetId()})
	if err != nil || len(result.GetSessions()) != 1 || result.GetSessions()[0].GetIp() != ip ||
		result.GetSessions()[0].GetRevokedAt() == nil || result.GetSessions()[0].GetRevokeReason() != "admin" {
		t.Fatal("session list omitted revocation state")
	}
	if _, err := s.Sessions.RevokeUserSessions(ctx, &wardv1.RevokeUserSessionsRequest{TenantId: tenantID, UserId: member.GetId()}); err != nil {
		t.Fatal("admin could not revoke sessions for a user")
	}
	for range 2 {
		if got, err := s.Users.DisableUser(ctx, &wardv1.DisableUserRequest{TenantId: tenantID, Id: member.GetId()}); err != nil || got.GetStatus() != store.Disabled {
			t.Fatal("admin could not disable ordinary user")
		}
	}
	for range 2 {
		if got, err := s.Users.EnableUser(ctx, &wardv1.EnableUserRequest{TenantId: tenantID, Id: member.GetId()}); err != nil || got.GetStatus() != store.Active {
			t.Fatal("admin could not re-enable ordinary user")
		}
	}
	reset := &wardv1.ResetPasswordRequest{TenantId: tenantID, Id: member.GetId(), Password: member.GetEmail()}
	if _, err := s.Users.ResetPassword(ctx, reset); err == nil {
		t.Fatal("email address passed the password reset policy")
	}
	reset.Password = "synthetic-reset-password"
	if _, err := s.Users.ResetPassword(ctx, reset); err != nil {
		t.Fatal("admin could not reset another user's password")
	}
	if _, err := s.Users.DeleteUser(ctx, &wardv1.DeleteUserRequest{TenantId: tenantID, Id: member.GetId()}); err != nil {
		t.Fatal("ordinary user was retained despite a separate active administrator")
	}
	claims, _ := seal.FromContext(ctx)
	log, err := s.Audit.ListAuditEvents(ctx, &wardv1.ListAuditEventsRequest{
		TenantId: tenantID, ActorId: claims.Subject, Action: "user.deleted",
		Since: timestamppb.New(now.Add(-time.Second)), Until: timestamppb.New(now.Add(time.Second)),
	})
	if err != nil || len(log.GetEvents()) != 1 || log.GetEvents()[0].GetTargetId() != member.GetId() ||
		log.GetEvents()[0].GetActorId() != claims.Subject || log.GetEvents()[0].GetTenantId() != tenantID {
		t.Fatal("audit filters did not preserve actor and target")
	}
}

func seedAdminRole(t *testing.T, st *store.Store, tenant, owner uuid.UUID, now time.Time) {
	t.Helper()
	id := uuid.NewV7()
	if _, err := st.DB.Exec(t.Context(), `
		INSERT INTO roles (id, tenant_id, name, description, scopes, builtin, created_at, updated_at, version)
		VALUES (@id, @tenant, 'platform-admin', '', ARRAY[]::text[], TRUE, @now, @now, 1)
	`, cask.Args{"id": id, "tenant": tenant, "now": now}); err != nil {
		t.Fatal("cannot create the fixture role")
	}
	if err := st.UserRoles.Insert(t.Context(), &store.UserRole{UserID: owner, RoleID: id}); err != nil {
		t.Fatal("cannot assign fixture role")
	}
}

func openStore(t *testing.T, now time.Time) *store.Store {
	t.Helper()
	dsn := os.Getenv("WARD_TEST_DATABASE_URL")
	u, err := url.Parse(dsn)
	if err != nil || dsn == "" {
		t.Fatal("set WARD_TEST_DATABASE_URL or run make integration")
	}
	root, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatal("cannot open integration database")
	}
	t.Cleanup(func() { _ = root.Close() })
	schema := "admin_" + strings.ReplaceAll(uuid.NewV7().String(), "-", "")
	if _, err := root.ExecContext(t.Context(), "CREATE SCHEMA "+schema); err != nil {
		t.Fatal("cannot isolate management integration schema")
	}
	t.Cleanup(func() {
		if _, err := root.ExecContext(context.Background(), "DROP SCHEMA "+schema+" CASCADE"); err != nil {
			t.Error("cannot remove the management integration schema")
		}
	})
	params := u.Query()
	params.Set("search_path", schema)
	u.RawQuery = params.Encode()
	pool, err := sql.Open("pgx", u.String())
	if err != nil {
		t.Fatal("cannot open isolated integration schema")
	}
	t.Cleanup(func() { _ = pool.Close() })
	db, err := cask.New(pool, cask.Config{Dialect: cask.Postgres, Now: func() time.Time { return now }})
	if err != nil || db.Migrate(t.Context(), migrations.Files) != nil {
		t.Fatal("cannot configure or migrate the management integration schema")
	}
	return store.New(db)
}
