//go:build integration

package e2e

import (
	"net/http"
	"testing"

	"github.com/luminyra/cask"
	"github.com/luminyra/cask/casktest"
	"github.com/luminyra/cask/postgres"
	"github.com/luminyra/ward/internal/port/rpc"
)

// Apps that share their users share the policy of who may join them, and one
// that ward cannot check invitations for starts with a warning.
func TestAppsOfAPoolShareTheirAdmission(t *testing.T) {
	t.Parallel()
	dsn := casktest.URL(t, "WARD_TEST_DATABASE_URL")
	h := startReplica(t, issuer, dsn)
	c := h.c
	create := func(body string) (id, admission string) {
		t.Helper()
		r := c.do("POST", "/v1/apps", admin(), body)
		if r.status != http.StatusOK {
			t.Fatalf("create: %d %v", r.status, r.body)
		}
		id, _ = r.body["appId"].(string)
		admission, _ = r.body["admission"].(string)
		return id, admission
	}
	set := func(id, policy string) response {
		return c.do("POST", "/v1/apps/"+id+":setSignUp", admin(), `{"identifiers":["email"],"admission":"`+policy+`"}`)
	}
	register := func(c client, id, email string) response {
		return c.do("POST", "/v1/users:register", map[string]string{rpc.AppHeader: id}, `{"email":"`+email+`","password":"`+password+`"}`)
	}
	shop, _ := create(`{"name":"Shop"}`)
	blog, _ := create(`{"name":"Blog","shareUsersWith":"` + shop + `"}`)
	if r := register(c, blog, "ada@example.test"); r.status != http.StatusOK {
		t.Fatalf("register: %d %v", r.status, r.body)
	}
	if r := set(shop, "invite_only"); r.status != http.StatusBadRequest {
		t.Fatalf("invite_only without a key: %d %v", r.status, r.body)
	}
	if r := set(shop, "closed"); r.status != http.StatusOK || r.body["admission"] != "closed" {
		t.Fatalf("close: %d %v", r.status, r.body)
	}
	if r := c.do("GET", "/v1/apps/"+blog, admin(), ""); r.body["admission"] != "closed" {
		t.Fatalf("the sibling: %v", r.body)
	}
	if r := register(c, blog, "eve@example.test"); reason(r) != "SIGN_UP_CLOSED" {
		t.Fatalf("register beside a closed app: %d %v", r.status, r.body)
	}
	if _, policy := create(`{"name":"News","shareUsersWith":"` + shop + `"}`); policy != "closed" {
		t.Fatalf("a new app of the pool is %s", policy)
	}

	// A database whose app is invite_only already, without a key.
	db, err := cask.Open(postgres.Driver, cask.PoolConfig{URL: dsn}, cask.Config{Dialect: cask.Postgres})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if _, err := db.Pool().ExecContext(t.Context(), `UPDATE apps SET admission = 'invite_only'`); err != nil {
		t.Fatal(err)
	}
	next := startReplica(t, issuer, dsn)
	if r := register(next.c, blog, "eve@example.test"); reason(r) != "INVITE_REQUIRED" {
		t.Fatalf("register without a code: %d %v", r.status, r.body)
	}
	signIn := next.c.do("POST", "/v1/sessions:login", map[string]string{rpc.AppHeader: blog}, `{"identifier":"ada@example.test","password":"`+password+`"}`)
	if signIn.status != http.StatusOK {
		t.Fatalf("an existing account signs in: %d %v", signIn.status, signIn.body)
	}
	warned := func(msg, app string) bool {
		return len(next.logRecords(t, func(r map[string]any) bool { return r["level"] == "WARN" && r["msg"] == msg && r["app"] == app })) == 1
	}
	if !warned("nobody can sign up: the app is invite_only and has no invitation key in beacon_tokens, or beacon_url is empty", shop) {
		t.Error("the operator was not told that the shop has no key")
	}
}
