//go:build integration

package e2e

import (
	"crypto/sha1" //nolint:gosec // What the range API is keyed by.
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/luminyra/ward/internal/port/rpc"
)

// With a range API configured, a password that it knows is refused.
func TestBreachedPasswords(t *testing.T) {
	t.Parallel()
	const exposed = "password1234567"
	digest := fmt.Sprintf("%X", sha1.Sum([]byte(exposed))) //nolint:gosec // As above.
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/range/"+digest[:5] {
			_, _ = io.WriteString(w, digest[5:]+":42\r\n")
		}
	}))
	defer api.Close()
	h := start(t, "[passwords]\nbreach_check_url = \""+api.URL+"/range\"\n")
	c := h.c

	appID, _ := c.do("POST", "/v1/apps", admin(), `{"name":"Shop"}`).body["appId"].(string)
	c.do("POST", "/v1/apps/"+appID+":setAllowedOrigins", admin(), `{"allowedOrigins":["`+appOrigin+`"]}`)
	browser := map[string]string{"Origin": appOrigin, rpc.AppHeader: appID}

	r := c.do("POST", "/v1/users:register", browser, `{"email":"ada@example.test","password":"`+exposed+`"}`)
	if r.status != http.StatusBadRequest || !containsReason(r, "BREACHED") {
		t.Fatalf("an exposed password: %d %v", r.status, r.body)
	}
	if r := c.do("POST", "/v1/users:register", browser, `{"email":"ada@example.test","password":"`+password+`"}`); r.status != http.StatusOK {
		t.Fatalf("another password: %d %v", r.status, r.body)
	}
}

// containsReason reports whether a field violation of r has the reason.
func containsReason(r response, reason string) bool {
	return strings.Contains(fmt.Sprint(r.body["details"]), "reason:"+reason)
}
