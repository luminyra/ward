//go:build integration

package e2e

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/luminyra/cask"
	"github.com/luminyra/cask/casktest"
	"github.com/luminyra/cask/postgres"
	"github.com/luminyra/ward/internal/port/rpc"
)

// A username that is an app's public name: chosen once a year, kept from
// others when it is left, and never one of the reserved ones.
func TestUsernamePolicy(t *testing.T) {
	t.Parallel()
	dsn := casktest.URL(t, "WARD_TEST_DATABASE_URL")
	h := startReplica(t, issuer, dsn)
	c := h.c
	appID, browser := shopWithAda(t, h)
	db, err := cask.Open(postgres.Driver, cask.PoolConfig{URL: dsn}, cask.Config{Dialect: cask.Postgres})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })

	r := c.do("GET", "/v1/apps/"+appID, admin(), "")
	if p, _ := r.body["usernamePolicy"].(map[string]any); p["changeInterval"] != "0s" || p["hold"] != "0s" {
		t.Fatalf("the default policy: %v", r.body)
	}
	if r := c.do("POST", "/v1/apps/"+appID+":setUsernamePolicy", admin(), `{"hold":"-1s"}`); r.status != http.StatusBadRequest {
		t.Fatalf("an invalid policy: %d %v", r.status, r.body)
	}
	r = c.do("POST", "/v1/apps/"+appID+":setUsernamePolicy", admin(), `{"changeInterval":"31536000s","hold":"7776000s","reserved":["Admin"]}`)
	if p, _ := r.body["usernamePolicy"].(map[string]any); r.status != http.StatusOK || p["changeInterval"] != "31536000s" || p["hold"] != "7776000s" {
		t.Fatalf("set the policy: %d %v", r.status, r.body)
	}
	c.do("POST", "/v1/apps/"+appID+":setSignUp", admin(), `{"identifiers":["username","email"]}`)

	me, _ := signIn(t, h, appID, "ada@example.test", password)
	if r := c.do("GET", "/v1/me", me, ""); r.status != http.StatusOK || r.body["nextUsernameChangeTime"] != nil {
		t.Fatalf("before the first choice: %d %v", r.status, r.body)
	}
	set := func(username string) response {
		return c.do("POST", "/v1/me:setUsername", me, `{"username":"`+username+`","password":"`+password+`"}`)
	}
	if r := set("admin"); r.status != http.StatusBadRequest || reason(r) != "USERNAME_RESERVED" {
		t.Fatalf("a reserved name: %d %v", r.status, r.body)
	}
	first := set("ada")
	next, _ := first.body["nextUsernameChangeTime"].(string)
	at, err := time.Parse(time.RFC3339, next)
	if first.status != http.StatusOK || err != nil || time.Until(at) < 364*24*time.Hour {
		t.Fatalf("the first name: %d %v", first.status, first.body)
	}
	if r := c.do("GET", "/v1/me", me, ""); r.body["nextUsernameChangeTime"] != next {
		t.Fatalf("the profile: %v, want %s", r.body, next)
	}
	soon := c.do("POST", "/v1/me:setUsername", with(me, "Accept-Language", "zh-CN"), `{"username":"countess","password":"`+password+`"}`)
	if soon.status != http.StatusBadRequest || reason(soon) != "USERNAME_CHANGED_RECENTLY" {
		t.Fatalf("a change too soon: %d %v", soon.status, soon.body)
	}
	if said := asJSON(t, soon.body); !strings.Contains(said, `"nextUsernameChangeTime":"`+next+`"`) || !strings.Contains(said, "用户名最近刚修改过") {
		t.Fatalf("a change too soon says %s, want %s", said, next)
	}

	// A year later.
	if _, err := db.Pool().ExecContext(t.Context(), `UPDATE users SET username_chosen_at = username_chosen_at - interval '365 days'`); err != nil {
		t.Fatal(err)
	}
	if r := set("countess"); r.status != http.StatusOK {
		t.Fatalf("a change in time: %d %v", r.status, r.body)
	}
	register := func(username string) response {
		return c.do("POST", "/v1/users:register", browser, `{"username":"`+username+`","password":"`+password+`"}`)
	}
	create := func(username string) response {
		return c.do("POST", "/v1/apps/"+appID+"/users", admin(), `{"username":"`+username+`","password":"`+password+`"}`)
	}
	if r := register("ADA"); r.status != http.StatusConflict || reason(r) != "USERNAME_TAKEN" {
		t.Fatalf("sign up with a held name: %d %v", r.status, r.body)
	}
	if r := create("ada"); reason(r) != "USERNAME_TAKEN" {
		t.Fatalf("the operator gives a held name: %d %v", r.status, r.body)
	}
	if r := register("Admin"); reason(r) != "USERNAME_RESERVED" {
		t.Fatalf("sign up with a reserved name: %d %v", r.status, r.body)
	}
	if r := create("admin"); r.status != http.StatusOK {
		t.Fatalf("the operator gives a reserved name: %d %v", r.status, r.body)
	}

	// The name of a deleted account is held as well, until its time is over.
	if r := c.do("POST", "/v1/me:delete", me, `{"password":"`+password+`"}`); r.status != http.StatusOK {
		t.Fatalf("delete: %d %v", r.status, r.body)
	}
	if r := c.do("POST", "/v1/users:register", map[string]string{rpc.AppHeader: appID}, `{"username":"countess","password":"`+password+`"}`); reason(r) != "USERNAME_TAKEN" {
		t.Fatalf("sign up with the name of a deleted account: %d %v", r.status, r.body)
	}
	if _, err := db.Pool().ExecContext(t.Context(), `UPDATE username_holds SET left_at = left_at - interval '90 days'`); err != nil {
		t.Fatal(err)
	}
	if r := register("countess"); r.status != http.StatusOK {
		t.Fatalf("a name that is free again: %d %v", r.status, r.body)
	}
}
