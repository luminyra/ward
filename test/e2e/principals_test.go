//go:build integration

package e2e

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"sync/atomic"
	"testing"

	"github.com/luminyra/ward/authz"
	ward "github.com/luminyra/ward/sdk"
)

// A machine's own token, from the token endpoint, passes the delegation API
// until the machine, its key or its owner is stopped, though the token
// itself would last longer.
func TestMachinePrincipals(t *testing.T) {
	var target atomic.Pointer[url.URL]
	public := httptest.NewServer(&httputil.ReverseProxy{Rewrite: func(r *httputil.ProxyRequest) { r.SetURL(target.Load()) }})
	t.Cleanup(public.Close)
	// This ward has no service identity, so its callers share the public
	// budget, which is small here.
	h := startAs(t, public.URL, `coffer_origin = "http://127.0.0.1:8174"`, "[rate_limits]\nclient_ip = \"1/1h burst=40\"")
	base, _ := url.Parse(h.c.base)
	target.Store(base)
	app := newClient(t, h, "Agents", "")
	secret := h.c.do("POST", "/v1/apps/"+app.id+"/secretKeys", admin(), "{}").body["secret"].(string)
	backend := map[string]string{"Authorization": "Bearer " + secret}
	call := func(path, body string) map[string]any {
		t.Helper()
		r := h.c.do("POST", path, backend, body)
		if r.status != http.StatusOK {
			t.Fatalf("%s: %d %v", path, r.status, r.body)
		}
		return r.body
	}
	owner := h.c.do("POST", "/v1/apps/"+app.id+"/users", admin(), `{"username":"ada","passwordHash":"`+bcryptOf(t)+`"}`).body["userId"].(string)
	id := call("/v1/machines", `{"kind":"agent","displayName":"Helper","ownerUserId":"`+owner+`","roles":["sandbox_builder"]}`)["machineId"].(string)
	key, pem, err := ward.GenerateMachineKey()
	if err != nil {
		t.Fatal(err)
	}
	quoted, _ := json.Marshal(pem)
	keyID := call("/v1/machines/"+id+"/keys", `{"publicKey":`+string(quoted)+`}`)["keyId"].(string)
	tokens, err := ward.NewMachineTokens(ward.MachineConfig{Issuer: public.URL, MachineID: id, Key: key})
	if err != nil {
		t.Fatal(err)
	}
	token, err := tokens.Token(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	c, err := authz.NewClient(h.c.base)
	if err != nil {
		t.Fatal(err)
	}
	p, err := c.Principals(t.Context(), token, owner)
	if err != nil || p.Caller.ID != id || p.Caller.Owner != owner || !p.Caller.Agent || !p.Caller.Builder || p.Caller.Manager || !p.Principals[owner].Active {
		t.Fatalf("%+v %v", p, err)
	}
	if _, err := c.Principals(t.Context(), token[:len(token)-4]+"AAAA"); !errors.Is(err, authz.ErrDenied) {
		t.Fatal(err)
	}
	refused := func(stop, body, undo, undoBody string) {
		t.Helper()
		call(stop, body)
		if _, err := c.Principals(t.Context(), token, owner); !errors.Is(err, authz.ErrDenied) {
			t.Fatalf("%s: %v", stop, err)
		}
		if undo != "" {
			call(undo, undoBody)
			if _, err := c.Principals(t.Context(), token, owner); err != nil {
				t.Fatalf("%s: %v", undo, err)
			}
		}
	}
	refused("/v1/machines/"+id+":disable", "{}", "/v1/machines/"+id+":enable", "{}")
	refused("/v1/machines/"+id+"/keys/"+keyID+":delete", "{}", "/v1/machines/"+id+"/keys", `{"publicKey":`+string(quoted)+`}`)
	// The budget of a caller that no service vouches for runs out.
	for i := 0; ; i++ {
		_, err := c.Principals(t.Context(), token)
		if errors.Is(err, authz.ErrRateLimited) {
			break
		}
		if err != nil || i > 50 {
			t.Fatal(i, err)
		}
	}
	h.secretsStayOutOfLogs(t, secret, token)
}
