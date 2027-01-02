//go:build integration

package e2e

import (
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/luminyra/cask/casktest"
	"github.com/luminyra/ward/internal/application/bootstrap"
)

const mcpAgent = "deck-mcp (claude-code/2.1)"

// toolAnswer is what a tool call answers.
type toolAnswer struct {
	status  int
	isError bool
	// body is the answer of ward's API, as the tool passes it on.
	body map[string]any
	text string
}

// mcp sends one MCP request to the console's endpoint.
func (c client) mcp(token, method string, params any) response {
	c.t.Helper()
	header := map[string]string{"Accept": "application/json, text/event-stream", "User-Agent": mcpAgent}
	if token != "" {
		header["Authorization"] = "Bearer " + token
	}
	return c.do("POST", "/console/mcp", header, asJSON(c.t, map[string]any{"jsonrpc": "2.0", "id": 1, "method": method, "params": params}))
}

func (c client) tool(token, name string, arguments map[string]any) toolAnswer {
	c.t.Helper()
	r := c.mcp(token, "tools/call", map[string]any{"name": name, "arguments": arguments})
	out := toolAnswer{status: r.status}
	result, _ := r.body["result"].(map[string]any)
	if content, _ := result["content"].([]any); len(content) > 0 {
		out.text, _ = content[0].(map[string]any)["text"].(string)
	}
	out.isError, _ = result["isError"].(bool)
	_ = json.Unmarshal([]byte(out.text), &out.body)
	if result == nil {
		c.t.Fatalf("%s: %d %v", name, r.status, r.body)
	}
	return out
}

// An AI that an operator signed in does what they may do, in their name, and
// ward's records tell its work from theirs.
func TestConsoleMCP(t *testing.T) {
	dsn := casktest.URL(t, "WARD_TEST_DATABASE_URL")
	made, err := bootstrapWard(t, dsn, bootstrap.Request{ConsoleURL: consoleURL, Username: "root"})
	if err != nil {
		t.Fatal(err)
	}
	h := startReplica(t, issuer, dsn)
	c := h.c
	consoleID := made.ClientID.String()
	root := chooseOwn(t, h, oidcClient{id: consoleID, redirect: consoleURL + "/", verifier: strings.Repeat("v", 50)}, made.Password, "a password of my own")

	// Nobody without a token, not even for the list.
	for _, token := range []string{"", "not.a.token"} {
		if r := c.mcp(token, "tools/list", nil); r.status != http.StatusUnauthorized || r.body["result"] != nil {
			t.Errorf("token %q: %d %v", token, r.status, r.body)
		}
	}
	// The admin token is an operator's, but of no account.
	if r := c.mcp(testAdminToken, "tools/list", nil); r.status != http.StatusForbidden || r.body["result"] != nil {
		t.Errorf("the admin token: %d %v", r.status, r.body)
	}
	list := c.mcp(root, "tools/list", nil)
	result, _ := list.body["result"].(map[string]any)
	tools, _ := result["tools"].([]any)
	if list.status != http.StatusOK || len(tools) < 70 || result["nextCursor"] != nil {
		t.Fatalf("tools/list: %d, %d tools", list.status, len(tools))
	}
	for _, tool := range tools {
		annotations, _ := tool.(map[string]any)["annotations"].(map[string]any)
		if _, ok := annotations["readOnlyHint"].(bool); !ok {
			t.Errorf("%v does not say whether it only reads", tool.(map[string]any)["name"])
		}
	}

	shop, _ := c.tool(root, "create_app", map[string]any{"name": "Shop", "closeSignUp": true}).body["appId"].(string)
	if got := c.tool(root, "get_app", map[string]any{"appId": shop}); got.isError || got.body["name"] != "Shop" {
		t.Fatalf("a read: %+v", got)
	}

	// Users of the console's app without the role are signed in, and may do
	// nothing.
	eve := c.tool(root, "create_user", map[string]any{"appId": consoleID, "username": "eve", "password": password})
	eveID, _ := eve.body["userId"].(string)
	signedIn := c.do("POST", "/v1/sessions:login", map[string]string{"X-Ward-App": consoleID, "Origin": consoleURL}, `{"identifier":"eve","password":"`+password+`"}`)
	eves, _ := signedIn.body["accessToken"].(string)
	for name, arguments := range map[string]map[string]any{
		"list_apps":  {},
		"rename_app": {"appId": shop, "name": "Eve's"},
		"set_roles":  {"appId": consoleID, "userId": eveID, "roles": []string{"ward.admin"}},
	} {
		if r := c.tool(eves, name, arguments); !r.isError || r.body["code"] != float64(7) && r.body["status"] != float64(http.StatusForbidden) {
			t.Errorf("%s without the role: %+v", name, r)
		}
	}

	// A change is recorded as the operator's, by way of MCP.
	key := c.tool(root, "create_secret_key", map[string]any{"appId": shop, "readOnly": true})
	secret, _ := key.body["secret"].(string)
	if key.isError || !strings.HasPrefix(secret, "rk_") {
		t.Fatalf("a new key: %v %v", key.isError, key.body["secretKey"])
	}
	events, _ := c.tool(root, "list_app_events", map[string]any{"appId": shop}).body["events"].([]any)
	rootID := claimsOf(t, root)["sub"]
	if len(events) != 1 || events[0].(map[string]any)["userId"] != rootID || events[0].(map[string]any)["userAgent"] != "mcp "+mcpAgent || events[0].(map[string]any)["type"] != "read_only_key_created" {
		t.Errorf("events: %v, want one by %v", events, rootID)
	}

	// The calls that an app's backend makes take the app as an argument.
	organization, _ := c.tool(root, "create_organization", map[string]any{"appId": shop, "name": "Acme"}).body["organizationId"].(string)
	named := c.tool(root, "get_organization", map[string]any{"appId": shop, "organizationId": organization})
	if organization == "" || named.body["name"] != "Acme" {
		t.Errorf("an organization: %+v", named)
	}
	machine := c.tool(root, "create_machine", map[string]any{"appId": shop, "kind": "bot", "displayName": "Robbie"})
	disabled := c.tool(root, "disable_machine", map[string]any{"appId": shop, "machineId": machine.body["machineId"]})
	if disabled.isError || disabled.body["disabled"] != true {
		t.Errorf("a machine: %+v", disabled)
	}
	// Its own account is the operator's.
	if mine := c.tool(root, "get_my_profile", nil); mine.body["userId"] != rootID {
		t.Errorf("the operator's account: %+v", mine)
	}

	// Errors are ward's own, with the code that says what to do.
	refused := c.tool(root, "delete_app", map[string]any{"appId": consoleID, "confirmName": "ward"})
	if !refused.isError || !strings.Contains(refused.text, "CONSOLE_APP") {
		t.Errorf("the console's app: %+v", refused)
	}
	if r := c.tool(root, "delete_app", map[string]any{"appId": shop, "confirmName": "Shop"}); r.isError {
		t.Errorf("delete: %+v", r)
	}
	if r := c.tool(root, "get_app", map[string]any{"appId": shop}); !r.isError || !strings.Contains(r.text, "APP_NOT_FOUND") {
		t.Errorf("a deleted app: %+v", r)
	}

	// The access log has each call under its path, with who made it, and no
	// secret.
	calls := h.logRecords(t, func(r map[string]any) bool {
		request, _ := r["request"].(map[string]any)
		return request != nil && request["path"] == "/v1/apps/"+shop+":delete" && request["user_agent"] == "mcp "+mcpAgent
	})
	if len(calls) != 1 || !slices.Contains([]any{calls[0]["user.id"]}, rootID) {
		t.Errorf("logged: %v", calls)
	}
	h.secretsStayOutOfLogs(t, root, eves, secret, password)
}
