//go:build integration

package e2e

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
)

// claimsOf returns the payload of a JWT, unverified.
func claimsOf(t *testing.T, jwt string) map[string]any {
	t.Helper()
	parts := strings.Split(jwt, ".")
	if len(parts) != 3 {
		t.Fatalf("not a JWT: %q", jwt)
	}
	raw, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		t.Fatal(err)
	}
	var claims map[string]any
	if err := json.Unmarshal(raw, &claims); err != nil {
		t.Fatal(err)
	}
	return claims
}

func TestDevicesPolicyPushAndSessionEnds(t *testing.T) {
	h := start(t)
	c := h.c
	appID, browser := shopWithAda(t, h)
	url, got := receiver(t)
	secret, _ := c.do("POST", "/v1/apps/"+appID+":setWebhook", admin(), `{"url":"`+url+`"}`).body["secret"].(string)
	key, _ := c.do("POST", "/v1/apps/"+appID+"/secretKeys", admin(), `{}`).body["secret"].(string)
	backend := map[string]string{"Authorization": "Bearer " + key}

	policy := c.do("POST", "/v1/apps/"+appID+":setLoginPolicy", admin(),
		`{"platformRules":[{"platform":"windows","conflict":"reject"},{"platform":"ios","conflict":"replace"}],"maxSessions":2}`)
	rules, _ := policy.body["loginPolicy"].(map[string]any)["platformRules"].([]any)
	if policy.status != http.StatusOK || len(rules) != 2 || rules[0].(map[string]any)["platform"] != "ios" {
		t.Fatalf("set policy: %d %v", policy.status, policy.body)
	}
	if bad := c.do("POST", "/v1/apps/"+appID+":setLoginPolicy", admin(), `{"platformRules":[{"platform":"ios","conflict":"kick"}]}`); bad.status != http.StatusBadRequest {
		t.Fatalf("a bad policy: %d %v", bad.status, bad.body)
	}

	// signInOn signs ada in on a device and returns the headers of her calls
	// on it, and the access token's claims.
	signInOn := func(device string) (map[string]string, map[string]any, response) {
		t.Helper()
		r := c.do("POST", "/v1/sessions:login", browser,
			`{"identifier":"ada@example.test","password":"`+password+`","device":`+device+`}`)
		access, _ := r.body["accessToken"].(string)
		if r.status != http.StatusOK {
			return nil, nil, r
		}
		return with(browser, "Authorization", "Bearer "+access), claimsOf(t, access), r
	}
	phone, claims, _ := signInOn(`{"deviceId":"phone-1","platform":"ios","name":"Ada's iPhone","model":"iPhone16,2","appVersion":"1.0"}`)
	if claims["device_id"] != "phone-1" || claims["platform"] != "ios" || claims["sid"] == nil {
		t.Fatalf("claims %v", claims)
	}
	phoneSession, _ := claims["sid"].(string)
	listed := c.do("GET", "/v1/me/sessions", phone, "")
	sessions, _ := listed.body["sessions"].([]any)
	if len(sessions) != 1 {
		t.Fatalf("sessions: %v", listed.body)
	}
	if d, _ := sessions[0].(map[string]any)["device"].(map[string]any); d["deviceId"] != "phone-1" || d["name"] != "Ada's iPhone" || d["appVersion"] != "1.0" {
		t.Fatalf("device %v", sessions[0])
	}
	// A browser that tells nothing signs in as before, without device claims.
	_, browserClaims, _ := signInOn(`null`)
	if _, ok := browserClaims["device_id"]; ok {
		t.Fatalf("a browser's claims %v", browserClaims)
	}

	// The phone registers for push, and the backend reads where to send.
	if r := c.do("POST", "/v1/me:setPushToken", phone, `{"provider":"apns","token":"00fc13ad"}`); r.status != http.StatusBadRequest {
		t.Fatalf("no environment: %d %v", r.status, r.body)
	}
	if r := c.do("POST", "/v1/me:setPushToken", phone, `{"provider":"apns","token":"00fc13ad","environment":"sandbox"}`); r.status != http.StatusOK {
		t.Fatalf("set push: %d %v", r.status, r.body)
	}
	// It holds a VoIP token beside it, for calls.
	if r := c.do("POST", "/v1/me:setPushToken", phone, `{"provider":"apns_voip","token":"beef","environment":"sandbox"}`); r.status != http.StatusOK {
		t.Fatalf("set voip: %d %v", r.status, r.body)
	}
	// pushed reads the next news of a session, of its push tokens.
	pushed := func(sessionID any, providers ...string) {
		t.Helper()
		n := nextOf(t, got, secret, "session.")
		if n.Type != "session.push_tokens_changed" || n.Data.AppID != appID || n.Data.SessionID != sessionID ||
			!slices.Equal(n.Data.Providers, providers) {
			t.Fatalf("push tokens %+v", n)
		}
	}
	pushed(phoneSession, "apns")
	pushed(phoneSession, "apns", "apns_voip")
	open := c.do("GET", "/v1/me/sessions", phone, "").body["sessions"].([]any)
	if !slices.ContainsFunc(open, func(s any) bool {
		return reflect.DeepEqual(s.(map[string]any)["pushProviders"], []any{"apns", "apns_voip"})
	}) {
		t.Fatalf("sessions %v", open)
	}
	userID := c.do("GET", "/v1/me", phone, "").body["userId"].(string)
	targets := func() []any {
		t.Helper()
		r := c.do("GET", "/v1/users/"+userID+"/pushTargets", backend, "")
		if r.status != http.StatusOK {
			t.Fatalf("push targets: %d %v", r.status, r.body)
		}
		list, _ := r.body["pushTargets"].([]any)
		return list
	}
	if list := targets(); len(list) != 2 || list[1].(map[string]any)["provider"] != "apns_voip" || list[0].(map[string]any)["token"] != "00fc13ad" ||
		list[0].(map[string]any)["environment"] != "sandbox" || list[0].(map[string]any)["sessionId"] != phoneSession {
		t.Fatalf("targets %v", list)
	}
	if r := c.do("GET", "/v1/users/"+userID+"/pushTargets", phone, ""); r.status/100 != 4 {
		t.Fatalf("a user read push targets: %d", r.status)
	}

	// The tablet replaces the phone, as the policy says for iOS: its push
	// token goes, and the backend hears of it.
	tablet, _, _ := signInOn(`{"deviceId":"tablet-1","platform":"ios"}`)
	n := nextOf(t, got, secret, "session.")
	if n.Type != "session.ended" || n.Data.SessionID != phoneSession || n.Data.UserID != userID || n.Data.Reason != "replaced" ||
		n.Data.Device.DeviceID != "phone-1" || n.Data.Device.Platform != "ios" || n.Data.AppID != appID {
		t.Fatalf("ended %+v", n)
	}
	if len(targets()) != 0 {
		t.Fatal("the replaced session kept its push token")
	}
	if r := c.do("GET", "/v1/me", phone, ""); reason(r) != "INVALID_ACCESS_TOKEN" {
		t.Fatalf("the replaced session still works: %d %v", r.status, r.body)
	}

	// On Windows a second device is refused.
	if _, _, r := signInOn(`{"deviceId":"pc-1","platform":"windows"}`); r.status != http.StatusOK {
		t.Fatalf("pc: %d %v", r.status, r.body)
	}
	if _, _, r := signInOn(`{"deviceId":"pc-2","platform":"windows"}`); r.status != http.StatusConflict || reason(r) != "ALREADY_SIGNED_IN" {
		t.Fatalf("a second pc: %d %v", r.status, r.body)
	}
	// The limit of two ended the least recently used session, the
	// browser's, when the PC signed in.
	if n := nextOf(t, got, secret, "session."); n.Data.Reason != "session_limit" || n.Data.Device.DeviceID != "" {
		t.Fatalf("limit %+v", n)
	}

	// The backend reports a dead token, which ward clears. The client had
	// registered it twice, as at two starts, which is one change.
	for range 2 {
		if r := c.do("POST", "/v1/me:setPushToken", tablet, `{"provider":"fcm","token":"dead"}`); r.status != http.StatusOK {
			t.Fatalf("set push: %d %v", r.status, r.body)
		}
	}
	tabletSession := targets()[0].(map[string]any)["sessionId"]
	pushed(tabletSession, "fcm")
	if r := c.do("POST", "/v1/users:unregisterPushToken", backend, `{"provider":"fcm","token":"dead"}`); r.status != http.StatusOK {
		t.Fatalf("unregister: %d %v", r.status, r.body)
	}
	if len(targets()) != 0 {
		t.Fatal("the dead token was kept")
	}
	pushed(tabletSession)

	// Signing every device out tells of each.
	if r := c.do("POST", "/v1/me/sessions:revokeAll", tablet, `{}`); r.status != http.StatusOK {
		t.Fatalf("revoke all: %d", r.status)
	}
	for range 2 {
		if n := nextOf(t, got, secret, "session."); n.Data.Reason != "revoked" {
			t.Fatalf("revoked %+v", n)
		}
	}
	select {
	case d := <-got:
		t.Fatalf("got %s", d.body)
	case <-time.After(2 * time.Second):
	}
}
