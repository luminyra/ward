//go:build integration

package e2e

import (
	"encoding/json"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/luminyra/ward/internal/port/rpc"
)

// deviceLogin is an app with a signed-in user, and what a test does with it.
type deviceLogin struct {
	*harness
	t     *testing.T
	appID string
	// app names the app as a browser does, and me is a signed-in phone.
	app, me map[string]string
	secrets []string
}

func startDeviceLogin(t *testing.T) *deviceLogin {
	t.Helper()
	d := &deviceLogin{harness: start(t), t: t}
	d.appID, _ = d.c.do("POST", "/v1/apps", admin(), `{"name":"Shop"}`).body["appId"].(string)
	d.app = map[string]string{rpc.AppHeader: d.appID}
	d.user("ada")
	d.me = d.signIn("ada")
	return d
}

func (d *deviceLogin) user(name string) {
	d.t.Helper()
	d.ok(d.c.do("POST", "/v1/apps/"+d.appID+"/users", admin(), `{"username":"`+name+`","passwordHash":"`+bcryptOf(d.t)+`"}`))
}

func (d *deviceLogin) signIn(name string) map[string]string {
	d.t.Helper()
	in := d.ok(d.c.do("POST", "/v1/sessions:login", d.app, `{"identifier":"`+name+`","password":"`+password+`","device":{"platform":"ios"}}`))
	return map[string]string{rpc.AppHeader: d.appID, "Authorization": "Bearer " + field(in, "accessToken")}
}

func (d *deviceLogin) ok(r response) response {
	d.t.Helper()
	if r.status != http.StatusOK {
		d.t.Fatalf("got %d %v", r.status, r.body)
	}
	return r
}

func (d *deviceLogin) refused(name string, r response, want string) {
	d.t.Helper()
	if r.status == http.StatusOK || reason(r) != want {
		d.t.Errorf("%s: got %d %v, want %s", name, r.status, r.body, want)
	}
}

func field(r response, name string) string {
	s, _ := r.body[name].(string)
	return s
}

func (d *deviceLogin) begin(method string) (code, secret string) {
	d.t.Helper()
	r := d.ok(d.c.do("POST", "/v1/sessions:beginDeviceLogin", d.app,
		`{"method":"`+method+`","device":{"deviceId":"mac-1","platform":"macos","name":"Ada's Mac"}}`))
	code, secret = field(r, "code"), field(r, "secret")
	d.secrets = append(d.secrets, code, secret)
	return code, secret
}

func (d *deviceLogin) post(path string, headers map[string]string, fields map[string]any) response {
	d.t.Helper()
	body, err := json.Marshal(fields)
	if err != nil {
		d.t.Fatal(err)
	}
	return d.c.do("POST", path, headers, string(body))
}

func (d *deviceLogin) claim(code string) response {
	d.t.Helper()
	return d.post("/v1/me:claimDeviceLogin", d.me, map[string]any{"code": code})
}

func (d *deviceLogin) status(secret string) response {
	d.t.Helper()
	return d.post("/v1/sessions:getDeviceLogin", d.app, map[string]any{"secret": secret})
}

func (d *deviceLogin) redeem(secret, completion string) response {
	d.t.Helper()
	return d.post("/v1/sessions:signInWithDevice", d.app, map[string]any{"secret": secret, "completion": completion})
}

// approve claims and approves the sign-in as its user would.
func (d *deviceLogin) approve(code, secret string) string {
	d.t.Helper()
	d.ok(d.claim(code))
	number := d.ok(d.status(secret)).body["number"]
	completion := field(d.ok(d.post("/v1/me:approveDeviceLogin", d.me, map[string]any{"code": code, "number": number})), "completion")
	d.secrets = append(d.secrets, completion)
	return completion
}

// A signed-in phone lets a desktop sign in, whose tokens the phone never sees,
// and every way around the approval is shut.
func TestSignInFromAnotherDevice(t *testing.T) {
	t.Parallel()
	d := startDeviceLogin(t)
	d.refused("while off", d.c.do("POST", "/v1/sessions:beginDeviceLogin", d.app, `{"method":"scan"}`), "SIGN_IN_METHOD_OFF")
	on := d.ok(d.c.do("POST", "/v1/apps/"+d.appID+":setDeviceLogin", admin(), `{"enabled":true}`))
	if on.body["deviceLogin"] != true {
		t.Fatalf("got %v", on.body)
	}

	code, secret := d.begin("scan")
	if s := d.ok(d.status(secret)); field(s, "state") != "waiting" || s.body["number"] != nil && s.body["number"] != 0.0 {
		t.Fatalf("got %v", s.body)
	}
	d.refused("before anything", d.redeem(secret, ""), "INVALID_DEVICE_LOGIN")
	claimed := d.ok(d.claim(code))
	device, _ := claimed.body["device"].(map[string]any)
	numbers, _ := claimed.body["numbers"].([]any)
	if field(claimed, "state") != "claimed" || field(claimed, "method") != "scan" || device["name"] != "Ada's Mac" || device["deviceId"] != nil && device["deviceId"] != "" || len(numbers) != 3 {
		t.Fatalf("got %v", claimed.body)
	}
	if s := d.ok(d.status(secret)); field(s, "state") != "claimed" || field(s, "displayName") != "ada" || s.body["number"] == 0.0 {
		t.Fatalf("got %v", s.body)
	}
	d.approve(code, secret)

	d.refused("the code alone", d.redeem(code, ""), "INVALID_DEVICE_LOGIN")
	other, _ := d.c.do("POST", "/v1/apps", admin(), `{"name":"Blog","shareUsersWith":"`+d.appID+`"}`).body["appId"].(string)
	d.ok(d.c.do("POST", "/v1/apps/"+other+":setDeviceLogin", admin(), `{"enabled":true}`))
	d.refused("another app of the pool", d.post("/v1/sessions:signInWithDevice", map[string]string{rpc.AppHeader: other}, map[string]any{"secret": secret}), "INVALID_DEVICE_LOGIN")

	// Of many devices with the secret one signs in.
	var (
		wg   sync.WaitGroup
		done atomic.Int32
		made atomic.Pointer[response]
	)
	for range 10 {
		wg.Go(func() {
			r := d.redeem(secret, "")
			switch {
			case r.status == http.StatusOK:
				done.Add(1)
				made.Store(&r)
			case reason(r) != "INVALID_DEVICE_LOGIN":
				t.Errorf("got %d %v", r.status, r.body)
			}
		})
	}
	wg.Wait()
	if done.Load() != 1 {
		t.Fatalf("signed in %d times", done.Load())
	}
	// A browser gets its refresh token as a cookie, here as elsewhere.
	r := *made.Load()
	if field(r, "accessToken") == "" || field(r, "refreshToken") != "" || cookie(r, "__Host-ward_rt_"+d.appID) == nil {
		t.Fatalf("got %v", r.body)
	}
	if s := d.ok(d.claim(code)); field(s, "state") != "signed_in" {
		t.Fatalf("the phone hears %v", s.body)
	}
	listed, _ := d.ok(d.c.do("GET", "/v1/me/sessions", d.me, "")).body["sessions"].([]any)
	if len(listed) != 2 {
		t.Fatalf("sessions: %v", listed)
	}
	var kinds []string
	events, _ := d.ok(d.c.do("GET", "/v1/me/events", d.me, "")).body["events"].([]any)
	for _, e := range events {
		kind, _ := e.(map[string]any)["type"].(string)
		kinds = append(kinds, kind)
	}
	if !strings.HasPrefix(strings.Join(kinds, " "), "signed_in sign_in_approved") {
		t.Errorf("events: %v from %v", kinds, events)
	}
	d.secretsStayOutOfLogs(t, append(d.secrets, field(r, "accessToken"))...)
}

func TestSignInThroughTheBrowser(t *testing.T) {
	t.Parallel()
	d := startDeviceLogin(t)
	d.ok(d.c.do("POST", "/v1/apps/"+d.appID+":setDeviceLogin", admin(), `{"enabled":true}`))
	code, secret := d.begin("browser")
	completion := d.approve(code, secret)
	if completion == "" {
		t.Fatal("no completion")
	}
	if s := d.ok(d.status(secret)); strings.Contains(strings.ToLower(jsonOf(t, s.body)), "completion") {
		t.Fatalf("the waiting device is told too much: %v", s.body)
	}
	d.refused("without the completion", d.redeem(secret, ""), "INVALID_DEVICE_LOGIN")
	d.refused("a wrong completion", d.redeem(secret, code), "INVALID_DEVICE_LOGIN")
	d.ok(d.redeem(secret, completion))
	d.refused("a replay", d.redeem(secret, completion), "INVALID_DEVICE_LOGIN")
	d.secretsStayOutOfLogs(t, d.secrets...)
}

func TestDeviceLoginEnds(t *testing.T) {
	t.Parallel()
	d := startDeviceLogin(t)
	d.ok(d.c.do("POST", "/v1/apps/"+d.appID+":setDeviceLogin", admin(), `{"enabled":true}`))
	d.user("eve")
	eve := d.signIn("eve")

	code, secret := d.begin("scan")
	d.ok(d.claim(code))
	d.refused("another user claims", d.post("/v1/me:claimDeviceLogin", eve, map[string]any{"code": code}), "INVALID_DEVICE_LOGIN")
	d.refused("another user approves", d.post("/v1/me:approveDeviceLogin", eve, map[string]any{"code": code}), "INVALID_DEVICE_LOGIN")
	d.refused("a browser claims", d.post("/v1/me:claimDeviceLogin", d.app, map[string]any{"code": code}), "INVALID_CREDENTIALS")
	d.refused("a wrong number", d.post("/v1/me:approveDeviceLogin", d.me, map[string]any{"code": code, "number": 1}), "DEVICE_LOGIN_MISMATCH")
	if s := d.ok(d.status(secret)); field(s, "state") != "refused" {
		t.Fatalf("got %v", s.body)
	}

	code, secret = d.begin("scan")
	d.ok(d.claim(code))
	d.ok(d.post("/v1/me:refuseDeviceLogin", d.me, map[string]any{"code": code}))
	if s := d.ok(d.status(secret)); field(s, "state") != "refused" {
		t.Fatalf("got %v", s.body)
	}

	code, secret = d.begin("scan")
	d.ok(d.claim(code))
	d.ok(d.post("/v1/sessions:cancelDeviceLogin", d.app, map[string]any{"secret": secret}))
	if s := d.ok(d.claim(code)); field(s, "state") != "cancelled" {
		t.Fatalf("got %v", s.body)
	}
	d.refused("cancelled", d.post("/v1/me:approveDeviceLogin", d.me, map[string]any{"code": code}), "INVALID_DEVICE_LOGIN")

	// Signing out everywhere takes the approval back.
	code, secret = d.begin("scan")
	d.approve(code, secret)
	d.ok(d.post("/v1/me/sessions:revokeAll", d.me, map[string]any{}))
	d.refused("after signing out everywhere", d.redeem(secret, ""), "INVALID_DEVICE_LOGIN")
	d.refused("approving signed out", d.claim(code), "INVALID_ACCESS_TOKEN")
}

func jsonOf(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// The sign-ins of one address are limited, and each asks in vain after that.
func TestDeviceLoginLimits(t *testing.T) {
	t.Parallel()
	h := start(t, "[rate_limits.device_logins]\nper_address = \"2/1h burst=2\"\n")
	appID, _ := h.c.do("POST", "/v1/apps", admin(), `{"name":"Shop"}`).body["appId"].(string)
	h.c.do("POST", "/v1/apps/"+appID+":setDeviceLogin", admin(), `{"enabled":true}`)
	from := map[string]string{rpc.AppHeader: appID, "X-Forwarded-For": "198.51.100.7"}
	for i := range 3 {
		r := h.c.do("POST", "/v1/sessions:beginDeviceLogin", from, `{"method":"scan"}`)
		if limited := reason(r) == "RATE_LIMITED"; limited != (i == 2) {
			t.Fatalf("sign-in %d: %d %v", i+1, r.status, r.body)
		}
	}
}
