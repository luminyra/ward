//go:build integration

package e2e

import (
	"net/http"
	"testing"

	"github.com/luminyra/ward/internal/port/rpc"
)

func TestRateLimits(t *testing.T) {
	h := start(t)
	c := h.c
	appID, _ := c.do("POST", "/v1/apps", admin(), `{"name":"Shop"}`).body["appId"].(string)
	app := map[string]string{rpc.AppHeader: appID}
	if r := c.do("POST", "/v1/users:register", app, `{"email":"bob@example.test","password":"`+password+`"}`); r.status != http.StatusOK {
		t.Fatalf("register: %d", r.status)
	}

	// One address guessing one account's password is stopped soon, while
	// the owner, who calls from elsewhere, is still served.
	wrong := `{"email":"bob@example.test","password":"wrong password!!"}`
	guesser := map[string]string{rpc.AppHeader: appID, "X-Forwarded-For": "192.0.2.10"}
	for i := range 10 {
		if r := c.do("POST", "/v1/sessions:login", guesser, wrong); r.status != http.StatusUnauthorized {
			t.Fatalf("attempt %d: %d", i+1, r.status)
		}
	}
	if r := c.do("POST", "/v1/sessions:login", guesser, wrong); r.status != http.StatusTooManyRequests || reason(r) != "RATE_LIMITED" {
		t.Fatalf("attempt 11: %d %v", r.status, r.body)
	}
	if r := c.do("POST", "/v1/sessions:login", app, wrong); r.status != http.StatusUnauthorized {
		t.Fatalf("another address after one was limited: %d %v", r.status, r.body)
	}

	// Many addresses are stopped together once the account's budget of 50
	// is spent: 11 attempts above took from it.
	for i := range 39 {
		if r := c.do("POST", "/v1/sessions:login", app, wrong); r.status != http.StatusUnauthorized {
			t.Fatalf("spread attempt %d: %d", i+1, r.status)
		}
	}
	if r := c.do("POST", "/v1/sessions:login", app, wrong); r.status != http.StatusTooManyRequests || reason(r) != "RATE_LIMITED" {
		t.Fatalf("over the account's budget: %d %v", r.status, r.body)
	}

	// One address is limited across accounts.
	same := map[string]string{rpc.AppHeader: appID, "X-Forwarded-For": "192.0.2.50"}
	limited := false
	for i := range 40 {
		email := `{"email":"user` + string(rune('a'+i%26)) + string(rune('a'+i/26)) + `@example.test","password":"x"}`
		if r := c.do("POST", "/v1/sessions:login", same, email); r.status == http.StatusTooManyRequests {
			limited = true
			break
		}
	}
	if !limited {
		t.Fatal("40 quick requests from one address were all served")
	}
}
