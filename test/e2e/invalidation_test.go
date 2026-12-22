//go:build integration

package e2e

import (
	"net/http"
	"os"
	"testing"
	"time"

	"github.com/luminyra/cask/casktest"
)

func TestReplicaRotation(t *testing.T) {
	for _, backend := range []string{"REDIS", "NATS"} {
		t.Run(backend, func(t *testing.T) {
			url := os.Getenv("WARD_TEST_" + backend + "_URL")
			if url == "" {
				t.Fatal("run make integration")
			}
			cfg := "[auth_cache]\nttl = \"1m\"\nsecret_key_ttl = \"1m\"\n"
			if backend == "REDIS" {
				cfg += "\n[redis]\nurl = \"" + url + "\"\n"
			} else {
				cfg += "\n[nats]\nurl = \"" + url + "\"\n"
			}
			dsn := casktest.URL(t, "WARD_TEST_DATABASE_URL")
			a := startReplica(t, issuer, dsn, cfg).c
			b := startReplica(t, issuer, dsn, cfg).c
			post := func(path, body string) map[string]any {
				t.Helper()
				r := a.do("POST", path, admin(), body)
				if r.status != 200 {
					t.Fatal(path, r.status)
				}
				return r.body
			}
			path := "/v1/apps/" + post("/v1/apps", `{"name":"Shop"}`)["appId"].(string)
			issue := func() (string, map[string]string) {
				k := post(path+"/secretKeys", "{}")
				return k["secretKey"].(map[string]any)["keyId"].(string), map[string]string{"Authorization": "Bearer " + k["secret"].(string)}
			}
			expect := func(status func() int, want int) {
				t.Helper()
				deadline := time.Now().Add(time.Second)
				for {
					got := status()
					if got == want {
						return
					}
					if time.Now().After(deadline) {
						t.Fatalf("replica status %d want %d before TTL", got, want)
					}
					time.Sleep(5 * time.Millisecond)
				}
			}
			auth := func(headers map[string]string) func() int {
				return func() int { return b.do("GET", "/v1/apps", headers, "").status }
			}
			id, old := issue()
			expect(auth(old), http.StatusForbidden)
			replacement, current := issue()
			post(path+"/secretKeys/"+id+":revoke", "{}")
			expect(auth(old), http.StatusUnauthorized)
			expect(auth(current), http.StatusForbidden)
			post(path+"/secretKeys/"+replacement+":revoke", "{}")
			expect(auth(current), http.StatusUnauthorized)
			preflight := func() int {
				return b.do("OPTIONS", "/v1/users:register", map[string]string{"Origin": appOrigin, "Access-Control-Request-Method": "POST"}, "").status
			}
			expect(preflight, http.StatusForbidden)
			post(path+":setAllowedOrigins", `{"allowedOrigins":["https://app.example.com"]}`)
			expect(preflight, http.StatusNoContent)
		})
	}
}
