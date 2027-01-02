//go:build integration

package e2e

import (
	"net/http"
	"os"
	"testing"

	"github.com/luminyra/ward/internal/port/rpc"
	"github.com/redis/go-redis/v9"
)

// The limits hold wherever their counts are kept.
func TestRateLimits(t *testing.T) {
	t.Parallel()
	testRateLimits(t, start(t))
}

func TestRateLimitsInRedis(t *testing.T) {
	url := os.Getenv("WARD_TEST_REDIS_URL")
	if url == "" {
		t.Fatal("set WARD_TEST_REDIS_URL or run make integration")
	}
	options, err := redis.ParseURL(url)
	if err != nil {
		t.Fatal("cannot read WARD_TEST_REDIS_URL")
	}
	client := redis.NewClient(options)
	t.Cleanup(func() { _ = client.Close() })
	// The accounts of this test are new, so each counter it makes is too.
	counters := func() int {
		keys, err := client.Keys(t.Context(), "ward:login/*").Result()
		if err != nil {
			t.Fatal(err)
		}
		return len(keys)
	}
	before := counters()
	testRateLimits(t, start(t, "[redis]\nurl = \""+url+"\"\n"))
	if counters() <= before {
		t.Error("no sign-in was counted in Redis")
	}
}

// While Redis cannot be reached, each instance counts on its own, and says
// so.
func TestRateLimitsWithoutRedis(t *testing.T) {
	t.Parallel()
	h := start(t, "[redis]\nurl = \"redis://:redis-password-0123@127.0.0.1:1/0\"\n")
	testRateLimits(t, h)
	if len(h.logRecords(t, func(r map[string]any) bool { return r["msg"] == "rate limit counted by this instance alone" })) == 0 {
		t.Error("nothing said that Redis was not counting")
	}
	h.secretsStayOutOfLogs(t, "redis-password-0123")
}

func testRateLimits(t *testing.T, h *harness) {
	t.Helper()
	c := h.c
	appID, _ := c.do("POST", "/v1/apps", admin(), `{"name":"Shop"}`).body["appId"].(string)
	app := map[string]string{rpc.AppHeader: appID}
	if r := c.do("POST", "/v1/users:register", app, `{"email":"bob@example.test","password":"`+password+`"}`); r.status != http.StatusOK {
		t.Fatalf("register: %d", r.status)
	}

	// One address guessing one account's password is stopped soon, while
	// the owner, who calls from elsewhere, is still served.
	wrong := `{"identifier":"bob@example.test","password":"wrong password!!"}`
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
	for range 40 {
		// Refused at once, without the time a failed sign-in takes, during
		// which the bucket would refill.
		if r := c.do("POST", "/v1/sessions:login", same, `{}`); r.status == http.StatusTooManyRequests {
			limited = true
			break
		}
	}
	if !limited {
		t.Fatal("40 quick requests from one address were all served")
	}
}
