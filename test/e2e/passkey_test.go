//go:build integration

package e2e

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/luminyra/ward/internal/domain/passkey/passkeytest"
	"github.com/luminyra/ward/internal/port/rpc"
)

// Passkeys: the operator names the domain, a signed-in user makes one, signs
// in with it and removes it.
func TestPasskeys(t *testing.T) {
	t.Parallel()
	h := start(t)
	c := h.c
	created := c.do("POST", "/v1/apps", admin(), `{"name":"Shop"}`)
	appID, _ := created.body["appId"].(string)
	app := map[string]string{rpc.AppHeader: appID}
	if r := c.do("POST", "/v1/sessions:beginPasskey", app, `{}`); reason(r) != "SIGN_IN_METHOD_OFF" {
		t.Fatalf("while off: %d %v", r.status, r.body)
	}
	c.do("POST", "/v1/apps/"+appID+":setAllowedOrigins", admin(), `{"allowedOrigins":["`+appOrigin+`"]}`)
	if r := c.do("POST", "/v1/apps/"+appID+":setPasskeys", admin(), `{"rpId":"https://example.com"}`); r.status != http.StatusBadRequest {
		t.Fatalf("a URL as the domain: %d %v", r.status, r.body)
	}
	set := c.do("POST", "/v1/apps/"+appID+":setPasskeys", admin(), `{"rpId":"Example.com"}`)
	if set.status != http.StatusOK || set.body["passkeyRpId"] != "example.com" {
		t.Fatalf("set: %d %v", set.status, set.body)
	}
	c.do("POST", "/v1/apps/"+appID+"/users", admin(), `{"username":"ada","passwordHash":"`+bcryptOf(t)+`"}`)

	in := c.do("POST", "/v1/sessions:login", app, `{"identifier":"ada","password":"`+password+`"}`)
	access, _ := in.body["accessToken"].(string)
	me := map[string]string{rpc.AppHeader: appID, "Authorization": "Bearer " + access}
	begun := c.do("POST", "/v1/me:beginPasskeyRegistration", me, `{"password":"`+password+`"}`)
	challenge, _ := begun.body["challengeId"].(string)
	options, _ := begun.body["options"].(map[string]any)
	if begun.status != http.StatusOK || challenge == "" || options["challenge"] == nil {
		t.Fatalf("begin registration: %d %v", begun.status, begun.body)
	}
	// The page is on the app's allowed origin, a subdomain of the passkeys'.
	device := passkeytest.New(appOrigin)
	answer := `{"challengeId":"` + challenge + `","name":"phone","credential":` + string(device.Register(options)) + `}`
	made := c.do("POST", "/v1/me/passkeys", me, answer)
	id, _ := made.body["passkeyId"].(string)
	if made.status != http.StatusOK || !isUUID(id) || made.body["name"] != "phone" {
		t.Fatalf("create: %d %v", made.status, made.body)
	}
	if r := c.do("POST", "/v1/me/passkeys", me, answer); reason(r) != "INVALID_PASSKEY" {
		t.Fatalf("an answer used twice: %d %v", r.status, r.body)
	}

	// ask starts a sign-in and returns the body that answers it.
	ask := func() string {
		t.Helper()
		r := c.do("POST", "/v1/sessions:beginPasskey", app, `{}`)
		challenge, _ := r.body["challengeId"].(string)
		options, _ := r.body["options"].(map[string]any)
		if r.status != http.StatusOK || challenge == "" || options["rpId"] != "example.com" {
			t.Fatalf("begin: %d %v", r.status, r.body)
		}
		return `{"challengeId":"` + challenge + `","device":{"platform":"web"},"credential":` + string(device.Assert(options)) + `}`
	}
	// A browser names the app and keeps the refresh token in a cookie, and an
	// access token it still attaches is left aside.
	browser := map[string]string{rpc.AppHeader: appID, "Authorization": "Bearer expired.access.token"}
	done := c.do("POST", "/v1/sessions:signInWithPasskey", browser, ask())
	if done.status != http.StatusOK || done.body["accessToken"] == "" || done.body["refreshToken"] != nil ||
		cookie(done, "__Host-ward_rt_"+appID) == nil {
		t.Fatalf("sign in: %d %v", done.status, done.body)
	}
	// An app of other users on the same domain does not take it.
	blog := c.do("POST", "/v1/apps", admin(), `{"name":"Blog"}`)
	blogID, _ := blog.body["appId"].(string)
	c.do("POST", "/v1/apps/"+blogID+":setPasskeys", admin(), `{"rpId":"example.com","origins":["`+appOrigin+`"]}`)
	r := c.do("POST", "/v1/sessions:beginPasskey", map[string]string{rpc.AppHeader: blogID}, `{}`)
	other, _ := r.body["options"].(map[string]any)
	otherChallenge, _ := r.body["challengeId"].(string)
	if r := c.do("POST", "/v1/sessions:signInWithPasskey", map[string]string{rpc.AppHeader: blogID},
		`{"challengeId":"`+otherChallenge+`","credential":`+string(device.Assert(other))+`}`); reason(r) != "INVALID_PASSKEY" {
		t.Fatalf("another pool: %d %v", r.status, r.body)
	}
	listed := c.do("GET", "/v1/me/passkeys", me, "")
	all, _ := listed.body["passkeys"].([]any)
	if len(all) != 1 || all[0].(map[string]any)["lastUsedTime"] == nil {
		t.Fatalf("list: %d %v", listed.status, listed.body)
	}
	device.Origin = "https://evil.test"
	if r := c.do("POST", "/v1/sessions:signInWithPasskey", app, ask()); reason(r) != "INVALID_PASSKEY" || r.status != http.StatusBadRequest {
		t.Fatalf("another origin: %d %v", r.status, r.body)
	}
	device.Origin = appOrigin
	// The log says which check failed.
	if !strings.Contains(h.logs.String(), `is not one of the app`) {
		t.Error("the log does not say why")
	}

	if r := c.do("POST", "/v1/me/passkeys/"+id+":delete", me, `{"password":"`+password+`"}`); r.status != http.StatusOK {
		t.Fatalf("delete: %d %v", r.status, r.body)
	}
	if r := c.do("POST", "/v1/sessions:signInWithPasskey", app, ask()); reason(r) != "INVALID_PASSKEY" {
		t.Fatalf("a removed passkey: %d %v", r.status, r.body)
	}
	var sent map[string]any
	if err := json.Unmarshal([]byte(answer), &sent); err != nil {
		t.Fatal(err)
	}
	h.secretsStayOutOfLogs(t, sent["credential"].(map[string]any)["response"].(map[string]any)["attestationObject"].(string))
}
