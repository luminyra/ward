//go:build integration

package e2e

import (
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"uuid"

	accessv1 "github.com/luminyra/ward/api/gen/go/ward/access/v1"
	"google.golang.org/genproto/googleapis/api/annotations"
	"google.golang.org/grpc/metadata"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/reflect/protoregistry"
)

var pathParameter = regexp.MustCompile(`\{(\w+)[^}]*\}`)

// A key that only reads finds the app's users and their roles, and gets nowhere
// else: not over HTTP, not over gRPC, and not at the OAuth endpoints.
func TestReadOnlyKeys(t *testing.T) {
	t.Parallel()
	h := start(t, "[authz]\nenabled = true\n")
	c := h.c
	shop, blog := newClient(t, h, "Shop", ""), newClient(t, h, "Blog", "")
	keys := "/v1/apps/" + shop.id + "/secretKeys"
	made := c.do("POST", keys, admin(), `{"readOnly":true}`)
	secret, _ := made.body["secret"].(string)
	info, _ := made.body["secretKey"].(map[string]any)
	if made.status != http.StatusOK || !strings.HasPrefix(secret, "rk_") || info["readOnly"] != true {
		t.Fatalf("create: %d %v", made.status, info)
	}
	reader := map[string]string{"Authorization": "Bearer " + secret}
	fullKey, _ := c.do("POST", keys, admin(), `{}`).body["secret"].(string)
	full := map[string]string{"Authorization": "Bearer " + fullKey}
	user := func(a oidcClient, name string) string {
		id, _ := c.do("POST", "/v1/apps/"+a.id+"/users", admin(), `{"username":"`+name+`","passwordHash":"`+bcryptOf(t)+`"}`).body["userId"].(string)
		return id
	}
	ada, stranger := user(shop, "ada"), user(blog, "eve")
	ok := func(method, path string, headers map[string]string, body string) map[string]any {
		t.Helper()
		r := c.do(method, path, headers, body)
		if r.status != http.StatusOK {
			t.Fatalf("%s %s: %d %v", method, path, r.status, r.body)
		}
		return r.body
	}

	// What it is for.
	ok("POST", "/v1/users/"+ada+":setRoles", full, `{"roles":["lark.admin"]}`)
	org, _ := ok("POST", "/v1/organizations", full, `{"name":"Acme"}`)["organizationId"].(string)
	ok("POST", "/v1/organizations/"+org+"/members/"+ada+":set", full, `{"roles":["owner"]}`)
	session := ok("POST", "/v1/sessions:login", full, `{"identifier":"ada","password":"`+password+`"}`)
	access, _ := session["accessToken"].(string)
	refresh, _ := session["refreshToken"].(string)
	ok("POST", "/v1/me:setPushToken", map[string]string{"X-Ward-App": shop.id, "Authorization": "Bearer " + access}, `{"provider":"fcm","token":"tok-1"}`)
	if key := ok("GET", "/v1/access/key", reader, ""); key["appId"] != shop.id || key["readOnly"] != true {
		t.Errorf("the calling key: %v", key)
	}
	if key := ok("GET", "/v1/access/key", full, ""); key["appId"] != shop.id || key["readOnly"] == true {
		t.Errorf("the full key: %v", key)
	}
	if got := ok("GET", "/v1/users/"+ada, reader, ""); got["username"] != "ada" {
		t.Errorf("user: %v", got)
	}
	if users, _ := ok("GET", "/v1/access/users?roles=lark.admin", reader, "")["users"].([]any); len(users) != 1 {
		t.Errorf("who has the role: %v", users)
	}
	if members, _ := ok("GET", "/v1/organizations/"+org+"/members", reader, "")["members"].([]any); len(members) != 1 {
		t.Errorf("members: %v", members)
	}
	target := func(headers map[string]string) map[string]any {
		t.Helper()
		targets, _ := ok("GET", "/v1/users/"+ada+"/pushTargets", headers, "")["pushTargets"].([]any)
		if len(targets) != 1 {
			t.Fatalf("push targets: %v", targets)
		}
		return targets[0].(map[string]any)
	}
	if got := target(reader); got["token"] != "tok-1" || got["sessionId"] != "" {
		t.Errorf("push target: %v", got)
	}
	if got := target(full); got["sessionId"] == "" {
		t.Errorf("push target of a full key: %v", got)
	}
	machine, _ := ok("POST", "/v1/machines", full, `{"kind":"agent","displayName":"Helper","ownerUserId":"`+ada+`"}`)["machineId"].(string)
	if got := ok("GET", "/v1/machines/"+machine, reader, ""); got["machineId"] != machine {
		t.Errorf("machine: %v", got)
	}
	if r := c.do("GET", "/v1/users/"+stranger, reader, ""); reason(r) != "USER_NOT_FOUND" {
		t.Errorf("a user of another app: %d %v", r.status, r.body)
	}

	// Every method by its route and by gRPC. A body that would do something
	// goes along with those that take one.
	admitted := 0
	protoregistry.GlobalFiles.RangeFiles(func(f protoreflect.FileDescriptor) bool {
		if !strings.HasPrefix(string(f.Package()), "ward.") {
			return true
		}
		for i := range f.Services().Len() {
			methods := f.Services().Get(i).Methods()
			for j := range methods.Len() {
				m := methods.Get(j)
				rule, _ := proto.GetExtension(m.Options(), annotations.E_Http).(*annotations.HttpRule)
				method, path := verbOf(rule)
				if path == "" {
					t.Errorf("%s has no route", m.FullName())
					continue
				}
				path = pathParameter.ReplaceAllStringFunc(path, func(p string) string {
					switch {
					case strings.HasPrefix(p, "{app_id"):
						return shop.id
					case strings.HasPrefix(p, "{user_id"):
						return ada
					case strings.HasPrefix(p, "{organization_id"):
						return org
					}
					return uuid.NewV7().String()
				})
				body := ""
				if method != http.MethodGet && method != http.MethodDelete {
					body = "{}"
				}
				r := c.do(method, path, reader, body)
				grpcErr := h.conn.Invoke(metadata.AppendToOutgoingContext(t.Context(), "authorization", "Bearer "+secret),
					"/"+string(m.Parent().FullName())+"/"+string(m.Name()), &accessv1.GetCallingKeyRequest{}, &accessv1.GetCallingKeyRequest{})
				refused := grpcErr != nil && strings.Contains(grpcErr.Error(), "only reads users")
				if (r.status == http.StatusForbidden && reason(r) == "READ_ONLY_KEY") != refused {
					t.Errorf("%s: %d %s over HTTP, %v over gRPC", m.FullName(), r.status, reason(r), grpcErr)
				}
				if !refused {
					admitted++
					if method != http.MethodGet {
						t.Errorf("%s is no read, and was admitted", m.FullName())
					}
				}
			}
		}
		return true
	})
	if admitted != 10 {
		t.Errorf("%d methods admitted", admitted)
	}

	// The OAuth endpoints know it for no credential of the app, whose sessions
	// it cannot go on with or end.
	for _, path := range []string{"/oauth2/token", "/oauth2/revoke"} {
		form := url.Values{"grant_type": {"refresh_token"}, "client_id": {shop.id}, "client_secret": {secret}, "refresh_token": {refresh}, "token": {refresh}}
		req, _ := http.NewRequestWithContext(t.Context(), http.MethodPost, c.base+path, strings.NewReader(form.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusUnauthorized {
			t.Errorf("%s: %d", path, resp.StatusCode)
		}
	}
	if r := c.do("GET", "/oauth2/userinfo", reader, ""); r.status != http.StatusUnauthorized {
		t.Errorf("userinfo: %d", r.status)
	}
	if r := c.do("POST", "/v1/authz/principals", reader, `{"token":"`+secret+`"}`); r.status < 400 || r.status == http.StatusNotFound {
		t.Errorf("principals: %d %v", r.status, r.body)
	}
	ok("POST", "/v1/sessions:refresh", full, `{"refreshToken":"`+refresh+`"}`)

	// It stays what it is: nothing changes a key, and it says so in the list
	// and in the app's history.
	id, _ := info["keyId"].(string)
	if listed, _ := ok("GET", keys, admin(), "")["secretKeys"].([]any); len(listed) != 2 || listed[0].(map[string]any)["readOnly"] != true || listed[1].(map[string]any)["readOnly"] == true {
		t.Errorf("listed: %v", listed)
	}
	ok("POST", keys+"/"+id+":revoke", admin(), `{}`)
	if r := c.do("GET", "/v1/users/"+ada, reader, ""); r.status != http.StatusUnauthorized {
		t.Errorf("revoked: %d", r.status)
	}
	var history []string
	events, _ := ok("GET", "/v1/apps/"+shop.id+"/events", admin(), "")["events"].([]any)
	for _, e := range events {
		e := e.(map[string]any)
		history = append(history, e["type"].(string)+" "+e["keyHint"].(string))
	}
	hint, _ := info["hint"].(string)
	if want := "secret_key_revoked " + hint + ", secret_key_created " + fullKey[len(fullKey)-4:] + ", read_only_key_created " + hint; strings.Join(history, ", ") != want {
		t.Errorf("history: %v, want %s", history, want)
	}
	h.secretsStayOutOfLogs(t, secret, fullKey)
}

func verbOf(rule *annotations.HttpRule) (method, path string) {
	switch p := rule.GetPattern().(type) {
	case *annotations.HttpRule_Get:
		return http.MethodGet, p.Get
	case *annotations.HttpRule_Post:
		return http.MethodPost, p.Post
	case *annotations.HttpRule_Put:
		return http.MethodPut, p.Put
	case *annotations.HttpRule_Delete:
		return http.MethodDelete, p.Delete
	case *annotations.HttpRule_Patch:
		return http.MethodPatch, p.Patch
	}
	return "", ""
}
