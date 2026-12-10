//go:build integration

package auth

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/base64"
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
	"github.com/luminyra/resil"
	"github.com/luminyra/seal"
	wardv1 "github.com/luminyra/ward/api/ward/v1"
	"github.com/luminyra/ward/internal/config"
	"github.com/luminyra/ward/internal/secret"
	"github.com/luminyra/ward/internal/store"
	"github.com/luminyra/ward/migrations"
	"golang.org/x/crypto/argon2"
)

const fixturePassword = "synthetic-secret-for-a-user"

type fixture struct {
	service  *Service
	store    *store.Store
	now      time.Time
	tenant   store.Tenant
	user     store.User
	verifier *seal.Verifier
}

func authFixture(t *testing.T, burst int) *fixture {
	t.Helper()
	f := &fixture{now: time.Now().UTC().Truncate(time.Microsecond)}
	clock := func() time.Time { return f.now }
	f.store = openAuthStore(t, clock)
	f.tenant = store.Tenant{ID: uuid.NewV7(), Slug: "fixture", Name: "Fixture", Status: store.Active}
	if err := f.store.Tenants.Insert(t.Context(), &f.tenant); err != nil {
		t.Fatal("cannot create the tenant fixture")
	}
	passwords := secret.NewPasswords()
	hash, err := passwords.Hash(t.Context(), fixturePassword)
	if err != nil {
		t.Fatal("cannot hash the password fixture")
	}
	f.user = store.User{
		ID: uuid.NewV7(), TenantID: f.tenant.ID, Email: "user@ward.test", Status: store.Active,
		PasswordHash: hash, PasswordChangedAt: f.now, MustChangePassword: true,
	}
	if err := f.store.Users.Insert(t.Context(), &f.user); err != nil {
		t.Fatal("cannot create the user fixture")
	}
	cfg := config.Config{
		Issuer: "https://ward.test", Audience: []string{"api"}, FirstPartyClientID: "ward",
		AccessTTL: 15 * time.Minute, SessionIdle: 14 * 24 * time.Hour, SessionMax: 30 * 24 * time.Hour,
		LockoutThreshold: 5, LockoutWindow: 15 * time.Minute, LockoutDuration: 15 * time.Minute,
	}
	key, err := seal.GenerateKey("EdDSA")
	if err != nil {
		t.Fatal("cannot generate the test signing key")
	}
	ring, err := seal.NewKeyRing(key)
	if err != nil {
		t.Fatal("cannot initialize the test ring")
	}
	signer, err := seal.NewSigner(seal.SignerConfig{Issuer: cfg.Issuer, Keys: ring, TTL: cfg.AccessTTL, Now: clock})
	if err != nil {
		t.Fatal("cannot configure the test signer")
	}
	f.verifier, err = seal.NewVerifier(seal.VerifierConfig{Issuer: cfg.Issuer, Audience: cfg.Audience, Keys: ring, Now: clock})
	if err != nil {
		t.Fatal("cannot configure the test verifier")
	}
	limiter, err := resil.NewLimiter(resil.LimiterConfig{Rate: 1, Per: time.Hour, Burst: burst})
	if err != nil {
		t.Fatal("cannot configure the test limiter")
	}
	f.service = New(f.store, passwords, limiter, cfg, clock, signer.Sign, func(ctx context.Context, event store.AuditEvent) error {
		if f.store.DB.TxOf(ctx) == nil {
			return errors.New("audit called without the login/session transaction")
		}
		event.ID = uuid.NewV7()
		event.Detail = cask.JSON[jsontext.Value]{V: jsontext.Value(`{}`)}
		return f.store.Audit.Insert(ctx, &event)
	})
	return f
}

func (f *fixture) login(t *testing.T) *wardv1.Tokens {
	t.Helper()
	resp, err := f.service.Login(t.Context(), &wardv1.LoginRequest{Tenant: f.tenant.Slug, Email: f.user.Email, Password: fixturePassword})
	if err != nil || resp.GetAccessToken() == "" || resp.GetRefreshToken() == "" || resp.GetExpiresIn() != 900 {
		t.Fatal("fixture login failed")
	}
	return resp
}

func TestSessionLifecycle(t *testing.T) {
	f := authFixture(t, 20)
	tokens := f.login(t)
	claims, err := f.verifier.Verify(t.Context(), tokens.GetAccessToken())
	if err != nil || claims.Subject != f.user.ID.String() || claims.Tenant != f.tenant.ID.String() ||
		len(claims.Scopes) != 0 || !tokens.GetPasswordChangeRequired() {
		t.Fatal("first sign-in did not issue a password-change token")
	}
	f.user.MustChangePassword = false
	if err := f.store.Users.Update(t.Context(), &f.user, &f.user.MustChangePassword); err != nil {
		t.Fatal("cannot prepare a user who has changed their password")
	}
	f.now = f.now.Add(13 * 24 * time.Hour)
	f.tenant.Status = store.Suspended
	if err := f.store.Tenants.Update(t.Context(), &f.tenant, &f.tenant.Status); err != nil {
		t.Fatal("cannot suspend the tenant fixture")
	}
	request := &wardv1.RefreshRequest{RefreshToken: tokens.GetRefreshToken()}
	if _, err := f.service.Refresh(t.Context(), request); !errors.Is(err, tenantSuspended) {
		t.Fatal("suspended tenant was not denied refresh")
	}
	f.tenant.Status = store.Active
	if err := f.store.Tenants.Update(t.Context(), &f.tenant, &f.tenant.Status); err != nil {
		t.Fatal("cannot resume the tenant fixture")
	}
	fresh, err := f.service.Refresh(t.Context(), request)
	if err != nil || fresh.GetRefreshToken() == "" || fresh.GetPasswordChangeRequired() {
		t.Fatal("valid refresh failed")
	}
	claims, err = f.verifier.Verify(t.Context(), fresh.GetAccessToken())
	if err != nil || len(claims.Scopes) != 1 || claims.Scopes[0] != "ward.me" {
		t.Fatal("normal refresh did not issue user scopes")
	}
	f.now = f.now.Add(13 * 24 * time.Hour)
	latest, err := f.service.Refresh(t.Context(), &wardv1.RefreshRequest{RefreshToken: fresh.GetRefreshToken()})
	if err != nil || latest.GetRefreshToken() == "" {
		t.Fatal("valid refresh did not extend the idle timeout")
	}
	if _, err := f.service.Refresh(t.Context(), request); !errors.Is(err, invalidCredentials) {
		t.Fatal("reusing a consumed token must revoke the session")
	}
	if _, err := f.service.Refresh(t.Context(), &wardv1.RefreshRequest{RefreshToken: latest.GetRefreshToken()}); !errors.Is(err, invalidCredentials) {
		t.Fatal("successor token after reuse was still usable")
	}
	further := f.login(t)
	logout := &wardv1.LogoutRequest{RefreshToken: further.GetRefreshToken()}
	for range 2 {
		if _, err := f.service.Logout(t.Context(), logout); err != nil {
			t.Fatal("logout must be idempotent")
		}
	}
	if _, err := f.service.Logout(t.Context(), &wardv1.LogoutRequest{}); err != nil {
		t.Fatal("unknown refresh token disclosed its state on logout")
	}
	if _, err := f.service.Refresh(t.Context(), &wardv1.RefreshRequest{RefreshToken: further.GetRefreshToken()}); !errors.Is(err, invalidCredentials) {
		t.Fatal("logged out session was still usable")
	}
	for action, count := range map[string]int64{"login.succeeded": 2, "session.reuse_detected": 1, "session.revoked": 1} {
		if got, err := f.store.Audit.Count(t.Context(), cask.Args{"action": action}); err != nil || got != count {
			t.Fatal("audit operation count differs from the completed workflow")
		}
	}
}

func TestLockoutAndRateLimit(t *testing.T) {
	f := authFixture(t, 14)
	wrong := &wardv1.LoginRequest{Tenant: f.tenant.Slug, Email: f.user.Email, Password: "wrong-password-fixture"}
	unknown := &wardv1.LoginRequest{Tenant: f.tenant.Slug, Email: "does-not-exist@ward.test", Password: "wrong-password-fixture"}
	start := time.Now()
	if _, err := f.service.Login(t.Context(), unknown); !errors.Is(err, invalidCredentials) {
		t.Fatal("unknown tenant exposed its state")
	}
	unknownUserTime := time.Since(start)
	start = time.Now()
	if _, err := f.service.Login(t.Context(), wrong); !errors.Is(err, invalidCredentials) {
		t.Fatal("bad password exposed account state")
	}
	accountTime := time.Since(start)
	unknown.Tenant = "does-not-exist"
	if _, err := f.service.Login(t.Context(), unknown); !errors.Is(err, invalidCredentials) {
		t.Fatal("unknown tenant exposed its state")
	}
	if unknownUserTime > 10*accountTime || accountTime > 10*unknownUserTime {
		t.Fatal("password verification work differs by an order of magnitude")
	}
	for range 4 {
		if _, err := f.service.Login(t.Context(), wrong); !errors.Is(err, invalidCredentials) {
			t.Fatal("failure exceeded the password error's public detail")
		}
	}
	if _, err := f.service.Login(t.Context(), wrong); !errors.Is(err, loginLocked) {
		t.Fatal("the fifth failure did not lock the account")
	}
	f.now = f.now.Add(f.service.config.LockoutDuration)
	if _, err := f.service.Login(t.Context(), wrong); !errors.Is(err, invalidCredentials) {
		t.Fatal("expired lock was not released")
	}
	f.login(t)
	f.user.Status = store.Disabled
	if err := f.store.Users.Update(t.Context(), &f.user, &f.user.Status); err != nil {
		t.Fatal("cannot disable the fixture")
	}
	if _, err := f.service.Login(t.Context(), wrong); !errors.Is(err, invalidCredentials) {
		t.Fatal("a bad password disclosed disabled account status")
	}
	wrong.Password = fixturePassword
	if _, err := f.service.Login(t.Context(), wrong); !errors.Is(err, userDisabled) {
		t.Fatal("a disabled user with a valid password was not denied")
	}
	for range 2 {
		if _, err := f.service.Refresh(t.Context(), &wardv1.RefreshRequest{}); !errors.Is(err, invalidCredentials) {
			t.Fatal("empty refresh was not rejected")
		}
	}
	if _, err := f.service.Login(t.Context(), wrong); !errors.Is(err, rateLimited) {
		t.Fatal("login and refresh did not share the process limiter")
	}
}

func openAuthStore(t *testing.T, now func() time.Time) *store.Store {
	t.Helper()
	dsn := os.Getenv("WARD_TEST_DATABASE_URL")
	u, err := url.Parse(dsn)
	if err != nil || dsn == "" {
		t.Fatal("set WARD_TEST_DATABASE_URL or run make integration")
	}
	root, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatal("cannot open the integration database")
	}
	t.Cleanup(func() { _ = root.Close() })
	schema := "auth_" + strings.ReplaceAll(uuid.NewV7().String(), "-", "")
	if _, err := root.ExecContext(t.Context(), "CREATE SCHEMA "+schema); err != nil {
		t.Fatal("cannot isolate the authentication schema")
	}
	t.Cleanup(func() {
		if _, err := root.ExecContext(context.Background(), "DROP SCHEMA "+schema+" CASCADE"); err != nil {
			t.Error("cannot remove the authentication schema")
		}
	})
	params := u.Query()
	params.Set("search_path", schema)
	u.RawQuery = params.Encode()
	pool, err := sql.Open("pgx", u.String())
	if err != nil {
		t.Fatal("cannot open the authentication schema")
	}
	t.Cleanup(func() { _ = pool.Close() })
	db, err := cask.New(pool, cask.Config{Dialect: cask.Postgres, Now: now})
	if err != nil || db.Migrate(t.Context(), migrations.Files) != nil {
		t.Fatal("cannot migrate the authentication schema")
	}
	return store.New(db)
}

func TestRejectedWritesDoNotCommit(t *testing.T) {
	f := authFixture(t, 20)
	tokens := f.login(t)
	f.user.Status = store.Disabled
	if err := f.store.Users.Update(t.Context(), &f.user, &f.user.Status); err != nil {
		t.Fatal("cannot disable fixture")
	}
	request := &wardv1.RefreshRequest{RefreshToken: tokens.GetRefreshToken()}
	if _, err := f.service.Refresh(t.Context(), request); !errors.Is(err, userDisabled) {
		t.Fatal("refresh did not revoke a disabled user's session")
	}
	f.user.Status = store.Active
	if err := f.store.Users.Update(t.Context(), &f.user, &f.user.Status); err != nil {
		t.Fatal("cannot enable fixture")
	}
	if _, err := f.service.Refresh(t.Context(), request); !errors.Is(err, invalidCredentials) {
		t.Fatal("refresh token remained valid after disabled-user revocation")
	}

	f.service.record = func(context.Context, store.AuditEvent) error { return errors.New("fixture audit failure") }
	login := &wardv1.LoginRequest{Tenant: f.tenant.Slug, Email: f.user.Email, Password: fixturePassword}
	if _, err := f.service.Login(t.Context(), login); !errors.Is(err, errOperation) {
		t.Fatal("login succeeded without an audit record")
	}
	login.Password = "wrong-fixture-password"
	if _, err := f.service.Login(t.Context(), login); !errors.Is(err, errOperation) {
		t.Fatal("login failure failed to check the audit transaction")
	}
	if count, err := f.store.Sessions.Count(t.Context(), nil); err != nil || count != 1 {
		t.Fatal("audit failure did not roll back creation of the session")
	}
	if count, err := f.store.LoginFailure.Count(t.Context(), nil); err != nil || count != 0 {
		t.Fatal("audit failure did not roll back the lockout count")
	}

	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := f.service.Login(ctx, login); !errors.Is(err, errOperation) {
		t.Fatal("login returned a raw canceled query error")
	}
	if _, err := f.service.Logout(ctx, &wardv1.LogoutRequest{}); !errors.Is(err, errOperation) {
		t.Fatal("logout returned a raw canceled transaction error")
	}
	if _, err := f.service.Refresh(ctx, request); !errors.Is(err, errOperation) {
		t.Fatal("refresh returned a raw canceled transaction error")
	}
}

func TestPasswordUpgradeAndSigningFailure(t *testing.T) {
	f := authFixture(t, 10)
	salt := bytes.Repeat([]byte{1}, 16)
	derived := argon2.IDKey([]byte(fixturePassword), salt, 1, 1024, 1, 32)
	f.user.PasswordHash = "$argon2id$v=19$m=1024,t=1,p=1$" +
		base64.RawStdEncoding.EncodeToString(salt) + "$" + base64.RawStdEncoding.EncodeToString(derived)
	if err := f.store.Users.Update(t.Context(), &f.user, &f.user.PasswordHash); err != nil {
		t.Fatal("cannot prepare the older password profile")
	}
	f.login(t)
	upgraded, err := f.store.Users.Get(t.Context(), f.user.ID)
	if err != nil || !strings.HasPrefix(upgraded.PasswordHash, "$argon2id$v=19$m=19456,t=2,p=1$") {
		t.Fatal("successful login did not persist the upgraded password profile")
	}
	f.service.sign = func(context.Context, seal.Token) (string, error) { return "", errors.New("fixture signer failure") }
	_, err = f.service.Login(t.Context(), &wardv1.LoginRequest{Tenant: f.tenant.Slug, Email: f.user.Email, Password: fixturePassword})
	if !errors.Is(err, errOperation) {
		t.Fatal("signing failure was not handled by login")
	}
	if count, err := f.store.Sessions.Count(t.Context(), nil); err != nil || count != 1 {
		t.Fatal("signing failure did not roll back the session")
	}
}

func TestClientGrant(t *testing.T) {
	f := authFixture(t, 10)
	ctx := t.Context()
	identity := uuid.NewV7()
	clientID := secret.NewClientID()
	currentSecret := secret.NewClientSecret()
	previousSecret := secret.NewClientSecret()
	current := secret.Digest(currentSecret)
	previous := secret.Digest(previousSecret)
	expiration := f.now.Add(24 * time.Hour)
	scopes := []string{"orders.read", "orders.write", "ward.audit.read"}
	if _, err := f.store.DB.Exec(ctx, `
		INSERT INTO service_accounts (id, tenant_id, client_id, name, secret_hash, previous_secret_hash,
			previous_expires_at, scopes, status, created_at, updated_at, version)
		VALUES (@id, @tenant, @client, 'fixture', @current, @previous,
			@expiration, ARRAY[@scopes]::text[], 'active', @now, @now, 1)
	`, cask.Args{"id": identity, "tenant": f.tenant.ID, "client": clientID, "current": current[:],
		"previous": previous[:], "expiration": expiration, "scopes": scopes, "now": f.now}); err != nil {
		t.Fatal("cannot seed the service account fixture")
	}
	first, err := f.service.ClientCredentials(ctx, clientID, currentSecret, nil)
	if err != nil || first.Scope != "orders.read orders.write ward.audit.read" {
		t.Fatal("service grant without an explicit scope did not select every granted scope")
	}
	claims, err := f.verifier.Verify(ctx, first.AccessToken)
	if err != nil || claims.Subject != identity.String() || claims.Tenant != f.tenant.ID.String() ||
		string(claims.Raw["kind"]) != `"service"` || claims.Raw["sid"] != nil ||
		len(claims.Scopes) != 3 {
		t.Fatal("service token claims differ from the design")
	}
	issued := f.now
	f.now = f.now.Add(time.Second)
	subset, err := f.service.ClientCredentials(ctx, clientID, previousSecret, []string{"orders.read", "orders.read"})
	if err != nil || subset.Scope != "orders.read" {
		t.Fatal("previous secret or scope subset was rejected")
	}
	client, err := f.store.ClientByID(ctx, clientID)
	if err != nil || client.LastUsedAt == nil || !client.LastUsedAt.Equal(issued) {
		t.Fatal("the recent usage timestamp was written twice")
	}
	if _, err := f.service.ClientCredentials(ctx, clientID, currentSecret, []string{"orders.delete"}); !errors.Is(err, ErrInvalidScope) {
		t.Fatal("the client obtained an unauthorized scope")
	}
	if _, err := f.service.ClientCredentials(ctx, "unknown", previousSecret, nil); !errors.Is(err, ErrInvalidClient) {
		t.Fatal("unknown client did not return the uniform credentials error")
	}
	f.now = expiration
	if _, err := f.service.ClientCredentials(ctx, clientID, previousSecret, nil); !errors.Is(err, ErrInvalidClient) {
		t.Fatal("the previous secret did not expire at its boundary")
	}
	if _, err := f.service.ClientCredentials(ctx, clientID, currentSecret, nil); err != nil {
		t.Fatal("the current secret expired with the previous one")
	}
	f.tenant.Status = store.Suspended
	if err := f.store.Tenants.Update(ctx, &f.tenant, &f.tenant.Status); err != nil {
		t.Fatal("cannot suspend tenant fixture")
	}
	if _, err := f.service.ClientCredentials(ctx, clientID, currentSecret, nil); !errors.Is(err, ErrInvalidClient) {
		t.Fatal("client grant disclosed the tenant state")
	}
}

func TestMePasswordAndSessions(t *testing.T) {
	f := authFixture(t, 20)
	m := NewMe(f.service)
	tokens := f.login(t)
	outside := f.login(t)
	ctx, err := f.verifier.Authenticate(t.Context(), "Bearer "+tokens.GetAccessToken())
	if err != nil {
		t.Fatal("cannot authenticate the current session")
	}
	user, err := m.GetMe(ctx, &wardv1.GetMeRequest{})
	if err != nil || user.GetId() != f.user.ID.String() || !user.GetMustChangePassword() {
		t.Fatal("initial credential did not reach GetMe")
	}
	if _, err := m.GetMe(t.Context(), &wardv1.GetMeRequest{}); !errors.Is(err, invalidCredentials) {
		t.Fatal("missing claims reached GetMe")
	}
	if _, err := m.ChangePassword(ctx, &wardv1.ChangePasswordRequest{CurrentPassword: "wrong-fixture-current", NewPassword: "new-fixture-password"}); !errors.Is(err, invalidCredentials) {
		t.Fatal("incorrect current password passed")
	}
	if _, err := m.ChangePassword(ctx, &wardv1.ChangePasswordRequest{CurrentPassword: fixturePassword, NewPassword: f.user.Email}); err == nil {
		t.Fatal("email address was accepted as a password")
	}
	if _, err := m.ChangePassword(ctx, &wardv1.ChangePasswordRequest{CurrentPassword: fixturePassword, NewPassword: "new-fixture-password"}); err != nil {
		t.Fatal("fixture password change failed")
	}
	if _, err := f.service.Refresh(t.Context(), &wardv1.RefreshRequest{RefreshToken: outside.GetRefreshToken()}); !errors.Is(err, invalidCredentials) {
		t.Fatal("password change preserved another session")
	}
	fresh, err := f.service.Refresh(t.Context(), &wardv1.RefreshRequest{RefreshToken: tokens.GetRefreshToken()})
	if err != nil || fresh.GetPasswordChangeRequired() {
		t.Fatal("password change revoked the current session")
	}
	page, err := m.ListMySessions(ctx, &wardv1.ListMySessionsRequest{PageSize: 1, OrderBy: "created"})
	if err != nil || len(page.GetSessions()) != 1 || page.GetNextPageToken() == "" {
		t.Fatal("self-service session pagination failed")
	}
	next, err := m.ListMySessions(ctx, &wardv1.ListMySessionsRequest{PageSize: 1, OrderBy: "created", PageToken: page.GetNextPageToken()})
	if err != nil || len(next.GetSessions()) != 1 || next.GetSessions()[0].GetId() == page.GetSessions()[0].GetId() {
		t.Fatal("self-service page cursor did not advance")
	}
	if _, err := m.ListMySessions(ctx, &wardv1.ListMySessionsRequest{PageToken: "bad-fixture-cursor"}); !errors.Is(err, errOperation) {
		t.Fatal("list operation leaked a cursor decoder error")
	}
	if _, err := m.RevokeMySession(ctx, &wardv1.RevokeMySessionRequest{Id: "bad-fixture-id"}); !errors.Is(err, notFound) {
		t.Fatal("malformed session ID was not handled")
	}
	if _, err := m.RevokeMySession(ctx, &wardv1.RevokeMySessionRequest{Id: uuid.NewV7().String()}); !errors.Is(err, notFound) {
		t.Fatal("unknown session was not handled")
	}
	for _, session := range []*wardv1.Session{page.GetSessions()[0], next.GetSessions()[0]} {
		if _, err := m.RevokeMySession(ctx, &wardv1.RevokeMySessionRequest{Id: session.GetId()}); err != nil {
			t.Fatal("owner could not revoke their session")
		}
	}
	if _, err := f.service.Refresh(t.Context(), &wardv1.RefreshRequest{RefreshToken: fresh.GetRefreshToken()}); !errors.Is(err, invalidCredentials) {
		t.Fatal("self-service revoke preserved its refresh token")
	}
}
