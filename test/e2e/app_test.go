//go:build integration

package e2e

import (
	"net/http"
	"net/netip"
	"strings"
	"testing"
	"uuid"

	appv1 "github.com/luminyra/ward/api/gen/go/ward/app/v1"
	userv1 "github.com/luminyra/ward/api/gen/go/ward/user/v1"
	"github.com/luminyra/ward/internal/port/rpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
)

func TestAppSetupAndCallers(t *testing.T) {
	t.Parallel()
	h := start(t)
	c := h.c
	// The operator sets up an app.
	if r := c.do("POST", "/v1/apps", nil, `{"name":"Shop"}`); r.status != http.StatusUnauthorized {
		t.Fatalf("anonymous create: %d", r.status)
	}
	if r := c.do("POST", "/v1/apps", admin(), `{"name":"  "}`); r.status != http.StatusBadRequest {
		t.Fatalf("blank name: %d %v", r.status, r.body)
	}
	created := c.do("POST", "/v1/apps", admin(), `{"name":"Shop"}`)
	appID, _ := created.body["appId"].(string)
	if created.status != http.StatusOK || !isUUID(appID) {
		t.Fatalf("create: %d %v", created.status, created.body)
	}
	if r := c.do("POST", "/v1/apps/"+appID+":setAllowedOrigins", admin(), `{"allowedOrigins":["http://app.example.com"]}`); r.status != http.StatusBadRequest {
		t.Fatalf("insecure origin: %d %v", r.status, r.body)
	}
	if r := c.do("POST", "/v1/apps/"+appID+":setAllowedOrigins", admin(), `{"allowedOrigins":["https://APP.example.com"]}`); r.status != http.StatusOK ||
		r.body["allowedOrigins"].([]any)[0] != appOrigin {
		t.Fatalf("set origins: %d %v", r.status, r.body)
	}
	if r := c.do("GET", "/v1/apps/"+appID, admin(), ""); r.status != http.StatusOK || r.body["name"] != "Shop" {
		t.Fatalf("get: %d %v", r.status, r.body)
	}
	if r := c.do("GET", "/v1/apps", admin(), ""); r.status != http.StatusOK || len(r.body["apps"].([]any)) != 1 {
		t.Fatalf("list: %d %v", r.status, r.body)
	}
	for _, path := range []string{"/v1/apps/" + uuid.NewV7().String(), "/v1/apps/nope/secretKeys"} {
		if r := c.do("GET", path, admin(), ""); r.status != http.StatusNotFound {
			t.Fatalf("GET %s: %d", path, r.status)
		}
	}
	issued := c.do("POST", "/v1/apps/"+appID+"/secretKeys", admin(), `{}`)
	secret, _ := issued.body["secret"].(string)
	keyID, _ := issued.body["secretKey"].(map[string]any)["keyId"].(string)
	if issued.status != http.StatusOK || !strings.HasPrefix(secret, "sk_") || keyID == "" {
		t.Fatalf("issue key: %d %v", issued.status, issued.body)
	}

	// A browser on an allowed origin registers.
	browser := map[string]string{"Origin": appOrigin, rpc.AppHeader: appID}
	preflight := c.do("OPTIONS", "/v1/users:register", map[string]string{"Origin": appOrigin, "Access-Control-Request-Method": "POST"}, "")
	if preflight.status != http.StatusNoContent || preflight.header.Get("Access-Control-Allow-Origin") != appOrigin {
		t.Fatalf("preflight: %d %v", preflight.status, preflight.header)
	}
	body := `{"email":"ada@example.test","password":"` + password + `","displayName":"Ada"}`
	for _, b := range []string{body, strings.Replace(body, "ada@", "ADA@", 1)} {
		if r := c.do("POST", "/v1/users:register", browser, b); r.status != http.StatusOK || len(r.body) != 0 ||
			r.header.Get("Access-Control-Allow-Origin") != appOrigin {
			t.Fatalf("register (a duplicate must look the same): %d %v %v", r.status, r.body, r.header)
		}
	}
	for name, tc := range map[string]struct {
		header map[string]string
		body   string
		status int
	}{
		"other origin":     {map[string]string{"Origin": "https://evil.example.com", rpc.AppHeader: appID}, body, http.StatusForbidden},
		"invalid fields":   {browser, `{"email":"nope","password":"short"}`, http.StatusBadRequest},
		"no app":           {nil, body, http.StatusBadRequest},
		"unknown app":      {map[string]string{rpc.AppHeader: uuid.NewV7().String()}, body, http.StatusBadRequest},
		"browser as admin": {browser, `{"name":"x"}`, http.StatusUnauthorized},
	} {
		path := "/v1/users:register"
		if name == "browser as admin" {
			path = "/v1/apps"
		}
		if r := c.do("POST", path, tc.header, tc.body); r.status != tc.status {
			t.Errorf("%s: got %d %v, want %d", name, r.status, r.body, tc.status)
		}
	}

	// The app's backend registers over HTTP and native gRPC.
	if r := c.do("POST", "/v1/users:register", map[string]string{"Authorization": "Bearer " + secret}, strings.Replace(body, "ada@", "bob@", 1)); r.status != http.StatusOK {
		t.Fatalf("backend over HTTP: %d %v", r.status, r.body)
	}
	conn := h.conn
	backend := metadata.AppendToOutgoingContext(t.Context(), "authorization", "Bearer "+secret)
	users := userv1.NewUserServiceClient(conn)
	if _, err := users.Register(backend, &userv1.RegisterRequest{Email: "grace@example.test", Password: password}); err != nil {
		t.Fatalf("backend over gRPC: %v", err)
	}
	apps := appv1.NewAppServiceClient(conn)
	if _, err := apps.ListApps(backend, &appv1.ListAppsRequest{}); status.Code(err) != codes.PermissionDenied {
		t.Fatalf("a backend key administered apps: %v", err)
	}

	// The operator revokes the key, and it stops working at once.
	if r := c.do("POST", "/v1/apps/"+appID+"/secretKeys/"+keyID+":revoke", admin(), `{}`); r.status != http.StatusOK || r.body["revokeTime"] == nil {
		t.Fatalf("revoke: %d %v", r.status, r.body)
	}
	if r := c.do("POST", "/v1/apps/"+appID+"/secretKeys/not-a-uuid:revoke", admin(), `{}`); r.status != http.StatusNotFound {
		t.Fatalf("revoke unknown key: %d", r.status)
	}
	if r := c.do("GET", "/v1/apps/"+appID+"/secretKeys", admin(), ""); r.status != http.StatusOK || len(r.body["secretKeys"].([]any)) != 1 {
		t.Fatalf("list keys: %d %v", r.status, r.body)
	}
	if _, err := users.Register(backend, &userv1.RegisterRequest{Email: "eve@example.test", Password: password}); status.Code(err) != codes.Unauthenticated {
		t.Fatalf("a revoked key still works: %v", err)
	}

	// The owner of the duplicate address hears about the attempt.
	h.waitMail(t, "ADA@example.test", "Sign-up attempt for Shop")
	h.secretsStayOutOfLogs(t, password, secret, testAdminToken)

	// Each call logs with its request's trace and app, and the access log
	// shares the trace and names the app.
	traced := h.logRecords(t, func(r map[string]any) bool {
		return r["msg"] == "rpc call" && r["rpc.method"] == "/ward.user.v1.UserService/Register" &&
			r["app.id"] == appID && r["trace_id"] != nil
	})
	if len(traced) == 0 {
		t.Fatal("no call record carries its trace and app")
	}
	if access := h.logRecords(t, func(r map[string]any) bool {
		req, _ := r["request"].(map[string]any)
		return req != nil && req["path"] == "/v1/users:register" && r["trace_id"] == traced[0]["trace_id"]
	}); len(access) != 1 || access[0]["app.id"] != appID || !isAddr(access[0]["request"].(map[string]any)["ip"]) {
		t.Fatalf("want one access record in the call's trace, with the app and client address: %v", access)
	}
}

// isAddr reports whether v is a bare IP address, without a port.
func isAddr(v any) bool {
	s, _ := v.(string)
	_, err := netip.ParseAddr(s)
	return err == nil
}
