//go:build integration

package app

import (
	"bytes"
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/base64"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"
	"uuid"

	"github.com/luminyra/cask"
	"github.com/luminyra/dove"
	wardv1 "github.com/luminyra/ward/api/ward/v1"
	"github.com/luminyra/ward/internal/config"
	"github.com/luminyra/ward/internal/secret"
	"github.com/luminyra/ward/internal/store"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
)

func TestAssembledWardPasswordAndSessionFlow(t *testing.T) {
	dsn := isolatedDatabase(t)
	const initialPassword = "synthetic-first-login-passphrase"
	const nextPassword = "synthetic-new-login-passphrase"
	const accountEmail = "platform-admin@example.test"
	var fixtureKey [32]byte
	rand.Read(fixtureKey[:])
	encodedKey := base64.StdEncoding.EncodeToString(fixtureKey[:])
	t.Setenv("WARD_DATABASE_URL", dsn)
	t.Setenv("WARD_ISSUER", "http://127.0.0.1:8080")
	t.Setenv("WARD_NATS_URL", "nats://127.0.0.1:4222")
	t.Setenv("WARD_KEK", encodedKey)
	t.Setenv("WARD_KEK_PREVIOUS", "")
	t.Setenv("WARD_BOOTSTRAP_PASSWORD", initialPassword)
	t.Setenv("WARD_BOOTSTRAP_EMAIL", accountEmail)
	t.Setenv("WARD_HTTP_ADDR", "127.0.0.1:0")
	t.Setenv("WARD_GRPC_ADDR", "127.0.0.1:0")
	cfg, err := config.Load()
	if err != nil {
		t.Fatal("cannot load fixture configuration")
	}

	platform := uuid.NewV7()
	broker := dove.NewMemory()
	defer broker.Close()
	var logs bytes.Buffer
	process, err := New(cfg, func(ctx context.Context, st *store.Store, passwords *secret.Passwords) error {
		// Seed the platform for this test. The production bootstrap uses
		// the same lifecycle stage and requires Cask array mapping.
		return seedPlatform(ctx, st, passwords, platform, accountEmail, initialPassword)
	}, broker, &logs, nil)
	if err != nil {
		t.Fatal("cannot assemble the ward process")
	}

	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	finished := make(chan error, 1)
	go func() { finished <- process.Run(ctx) }()
	stopped := false
	defer func() {
		if !stopped {
			cancel()
			<-finished
		}
	}()
	ticker := time.NewTicker(20 * time.Millisecond)
	defer ticker.Stop()
	for !process.app.Ready() {
		select {
		case <-ticker.C:
		case <-finished:
			stopped = true
			t.Fatal("ward exited before readiness")
		case <-ctx.Done():
			t.Fatal("ward did not become ready")
		}
	}

	client := &http.Client{Timeout: 3 * time.Second}
	defer client.CloseIdleConnections()
	call := func(method, path string, input proto.Message, token string, expected int) []byte {
		t.Helper()
		var requestBody io.Reader
		if input != nil {
			body, err := protojson.Marshal(input)
			if err != nil {
				t.Fatal("cannot encode the request fixture")
			}
			requestBody = bytes.NewReader(body)
		}
		req, err := http.NewRequestWithContext(ctx, method, "http://"+process.HTTPAddr().String()+path, requestBody)
		if err != nil {
			t.Fatal("cannot build the assembled-service request")
		}
		if input != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		res, err := client.Do(req)
		if err != nil {
			t.Fatal("assembled-service request did not complete")
		}
		defer res.Body.Close()
		if res.StatusCode != expected {
			t.Fatalf("status for %s = %d, want %d", path, res.StatusCode, expected)
		}
		b, err := io.ReadAll(res.Body)
		if err != nil {
			t.Fatal("cannot read the assembled-service response")
		}
		return b
	}
	login := func(password string) *wardv1.Tokens {
		t.Helper()
		response := new(wardv1.Tokens)
		body := call(http.MethodPost, "/v1/auth:login", &wardv1.LoginRequest{
			Tenant: "platform", Email: accountEmail, Password: password,
		}, "", http.StatusOK)
		if protojson.Unmarshal(body, response) != nil || response.GetAccessToken() == "" || response.GetRefreshToken() == "" {
			t.Fatal("assembled service did not issue usable credentials")
		}
		return response
	}
	const tenantPath = "/v1/tenants/"
	first := login(initialPassword)
	if !first.GetPasswordChangeRequired() {
		t.Fatal("initial credential unexpectedly had administrative scopes")
	}
	call(http.MethodGet, tenantPath+platform.String(), nil, first.GetAccessToken(), http.StatusForbidden)
	call(http.MethodPost, "/v1/me:changePassword", &wardv1.ChangePasswordRequest{
		CurrentPassword: initialPassword, NewPassword: nextPassword,
	}, first.GetAccessToken(), http.StatusOK)

	second := login(nextPassword)
	tenant := new(wardv1.Tenant)
	body := call(http.MethodGet, tenantPath+platform.String(), nil, second.GetAccessToken(), http.StatusOK)
	if protojson.Unmarshal(body, tenant) != nil || tenant.GetId() != platform.String() || second.GetPasswordChangeRequired() {
		t.Fatal("sign-in after password change lost platform access")
	}
	latest := new(wardv1.Tokens)
	body = call(http.MethodPost, "/v1/auth:refresh", &wardv1.RefreshRequest{
		RefreshToken: second.GetRefreshToken(),
	}, "", http.StatusOK)
	if protojson.Unmarshal(body, latest) != nil || latest.GetRefreshToken() == "" ||
		latest.GetRefreshToken() == second.GetRefreshToken() {
		t.Fatal("refresh did not rotate the credential")
	}
	call(http.MethodPost, "/v1/auth:logout", &wardv1.LogoutRequest{
		RefreshToken: latest.GetRefreshToken(),
	}, "", http.StatusOK)
	call(http.MethodPost, "/v1/auth:refresh", &wardv1.RefreshRequest{
		RefreshToken: latest.GetRefreshToken(),
	}, "", http.StatusUnauthorized)

	cancel()
	err = <-finished
	stopped = true
	if err != nil {
		t.Fatal("ward did not shut down cleanly")
	}
	for _, sensitive := range []string{initialPassword, nextPassword, encodedKey, dsn,
		first.GetAccessToken(), first.GetRefreshToken(), second.GetAccessToken(), second.GetRefreshToken(),
		latest.GetAccessToken(), latest.GetRefreshToken(),
	} {
		if strings.Contains(logs.String(), sensitive) {
			t.Fatal("live HTTP flow leaked a secret into process output")
		}
	}
}

func isolatedDatabase(t *testing.T) string {
	t.Helper()
	dsn := os.Getenv("WARD_TEST_DATABASE_URL")
	base, err := url.Parse(dsn)
	if err != nil || dsn == "" {
		t.Fatal("set WARD_TEST_DATABASE_URL or run make integration")
	}
	root, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatal("cannot open the integration database")
	}
	t.Cleanup(func() { _ = root.Close() })
	schema := "process_" + strings.ReplaceAll(uuid.NewV7().String(), "-", "")
	if _, err := root.ExecContext(t.Context(), "CREATE SCHEMA "+schema); err != nil {
		t.Fatal("cannot create the process integration schema")
	}
	t.Cleanup(func() {
		if _, err := root.ExecContext(context.Background(), "DROP SCHEMA "+schema+" CASCADE"); err != nil {
			t.Error("cannot clean up the process integration schema")
		}
	})
	params := base.Query()
	params.Set("search_path", schema)
	base.RawQuery = params.Encode()
	return base.String()
}

func seedPlatform(ctx context.Context, st *store.Store, passwords *secret.Passwords, platform uuid.UUID, email, password string) error {
	hash, err := passwords.Hash(ctx, password)
	if err != nil {
		return err
	}
	return st.DB.Tx(ctx, func(ctx context.Context) error {
		tenant := store.Tenant{ID: platform, Slug: "platform", Name: "Platform", Status: store.Active}
		if err := st.Tenants.Insert(ctx, &tenant); err != nil {
			return err
		}
		now := time.Now().UTC()
		owner := store.User{ID: uuid.NewV7(), TenantID: platform, Email: email, PasswordHash: hash,
			PasswordChangedAt: now, Status: store.Active, MustChangePassword: true}
		if err := st.Users.Insert(ctx, &owner); err != nil {
			return err
		}
		role := uuid.NewV7()
		if _, err := st.DB.Exec(ctx, `
			INSERT INTO roles (id, tenant_id, name, description, scopes, builtin, created_at, updated_at, version)
			VALUES (@role, @tenant, 'platform-admin', '', ARRAY['ward.tenants.read'], TRUE, @now, @now, 1)
		`, cask.Args{"role": role, "tenant": platform, "now": now}); err != nil {
			return err
		}
		return st.UserRoles.Insert(ctx, &store.UserRole{UserID: owner.ID, RoleID: role})
	})
}
