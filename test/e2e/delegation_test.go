//go:build integration

package e2e

import (
	"errors"
	"testing"

	"github.com/luminyra/ward/authz"
)

func TestDelegatedIdentity(t *testing.T) {
	h := start(t, `coffer_origin = "http://127.0.0.1:8174"`)
	app := newClient(t, h, "Delegations", "")
	call := func(path string, headers map[string]string, body string) map[string]any {
		t.Helper()
		result := h.c.do("POST", path, headers, body)
		if result.status != 200 {
			t.Fatalf("%s: status %d", path, result.status)
		}
		return result.body
	}
	secret := call("/v1/apps/"+app.id+"/secretKeys", admin(), "{}")["secret"].(string)
	backend := map[string]string{"Authorization": "Bearer " + secret}
	user := call("/v1/apps/"+app.id+"/users", admin(), `{"username":"assistant","passwordHash":"`+bcryptOf(t)+`"}`)["userId"].(string)
	org := call("/v1/organizations", backend, `{"name":"Team"}`)["organizationId"].(string)
	call("/v1/organizations/"+org+"/members/"+user+":set", backend, `{"roles":["credential_admin"]}`)
	login := call("/v1/sessions:login", backend, `{"identifier":"assistant","password":"`+password+`"}`)
	token := login["accessToken"].(string)
	client, err := authz.NewClient(h.c.base)
	if err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	a, err := client.Current(ctx, token)
	if err != nil || a.User != user || a.App != app.id || a.Org != "" || a.Session == "" {
		t.Fatal(a, err)
	}
	refreshed := call("/v1/sessions:refresh", backend, `{"refreshToken":"`+login["refreshToken"].(string)+`","organizationId":"`+org+`"}`)
	if _, err = client.Current(ctx, token); !errors.Is(err, authz.ErrDenied) {
		t.Fatal("old session scope accepted", err)
	}
	token = refreshed["accessToken"].(string)
	a, err = client.Current(ctx, token)
	if err != nil || a.Org != org || !a.Manager {
		t.Fatal(a, err)
	}
	call("/v1/users/"+user+":setRoles", backend, `{"roles":["agent"]}`)
	a, err = client.Current(ctx, token)
	if err != nil || a.Manager || !a.Agent {
		t.Fatal(a, err)
	}
	h.secretsStayOutOfLogs(t, secret, token)
}
