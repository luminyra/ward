//go:build integration

package e2e

import (
	"crypto/rand"
	"encoding/base32"
	"encoding/base64"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/luminyra/ward/internal/domain/factor/factortest"
	"github.com/luminyra/ward/internal/port/rpc"
	"golang.org/x/crypto/bcrypt"
)

// Signing in with a second factor: an authenticator is enrolled and then
// asked for, recovery codes stand in for it, and the operator resets it.
func TestSecondFactor(t *testing.T) {
	key := make([]byte, 32)
	_, _ = rand.Read(key)
	encryption := base64.StdEncoding.EncodeToString(key)
	h := start(t, "factors:\n  encryption_keys: "+encryption+"\n")
	c := h.c
	created := c.do("POST", "/v1/apps", admin(), `{"name":"Shop"}`)
	appID, _ := created.body["appId"].(string)
	app := map[string]string{rpc.AppHeader: appID}
	made := c.do("POST", "/v1/apps/"+appID+"/users", admin(), `{"username":"ada","passwordHash":"`+bcryptOf(t, password)+`"}`)
	userID, _ := made.body["userId"].(string)

	login := func() response {
		return c.do("POST", "/v1/sessions:login", app, `{"identifier":"ada","password":"`+password+`"}`)
	}
	in := login()
	access, _ := in.body["accessToken"].(string)
	if in.status != http.StatusOK || access == "" {
		t.Fatalf("sign in: %d %v", in.status, in.body)
	}
	me := map[string]string{rpc.AppHeader: appID, "Authorization": "Bearer " + access}
	elsewhere := login()
	refreshed := cookie(elsewhere, "__Host-ward_rt_"+appID)
	confirm := `{"password":"` + password + `"}`
	enrolled := c.do("POST", "/v1/me:enrollTotp", me, confirm)
	text, _ := enrolled.body["secret"].(string)
	secret, err := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(text)
	if err != nil || len(secret) != 20 {
		t.Fatalf("enroll: %d %v", enrolled.status, enrolled.body)
	}
	// The code before the current one, so that a sign-in may use that one.
	shown := factortest.Code(secret, time.Now().Add(-30*time.Second))
	confirmed := c.do("POST", "/v1/me:confirmTotp", me, `{"code":"`+shown+`"}`)
	recovery, _ := confirmed.body["codes"].([]any)
	if confirmed.status != http.StatusOK || len(recovery) != 10 {
		t.Fatalf("confirm: %d %v", confirmed.status, confirmed.body)
	}
	// Sessions that were never asked for the factor end.
	withCookie := map[string]string{rpc.AppHeader: appID, "Cookie": refreshed.Name + "=" + refreshed.Value}
	if r := c.do("POST", "/v1/sessions:refresh", withCookie, ""); reason(r) != "INVALID_REFRESH_TOKEN" {
		t.Fatalf("another session: %d %v", r.status, r.body)
	}

	// waits signs in as far as the second factor, and enter finishes.
	waits := func() string {
		t.Helper()
		r := login()
		second, _ := r.body["secondFactor"].(map[string]any)
		id, _ := second["challengeId"].(string)
		if r.status != http.StatusOK || id == "" || r.body["accessToken"] != "" || r.body["refreshTokenExpireTime"] != nil ||
			cookie(r, "__Host-ward_rt_"+appID) != nil {
			t.Fatalf("sign in: %d %v", r.status, r.body)
		}
		return id
	}
	enter := func(id, code string) response {
		return c.do("POST", "/v1/sessions:verifyFactor", app, `{"challengeId":"`+id+`","code":"`+code+`"}`)
	}
	id := waits()
	if r := enter(id, "000 00"); reason(r) != "INVALID_CODE" {
		t.Fatalf("a wrong code: %d %v", r.status, r.body)
	}
	current := factortest.Code(secret, time.Now())
	done := enter(id, current)
	if done.status != http.StatusOK || done.body["accessToken"] == "" || done.body["refreshToken"] != nil ||
		cookie(done, "__Host-ward_rt_"+appID) == nil {
		t.Fatalf("verify: %d %v", done.status, done.body)
	}
	if r := enter(id, current); reason(r) != "SIGN_IN_EXPIRED" || r.status != http.StatusUnauthorized {
		t.Fatalf("a finished sign-in: %d %v", r.status, r.body)
	}
	if r := enter(waits(), current); reason(r) != "INVALID_CODE" {
		t.Fatalf("a code used twice: %d %v", r.status, r.body)
	}
	spare, _ := recovery[0].(string)
	if r := enter(waits(), strings.ToUpper(spare)); r.status != http.StatusOK {
		t.Fatalf("a recovery code: %d %v", r.status, r.body)
	}
	status := c.do("GET", "/v1/me/factors", me, "")
	if status.body["totp"] != true || status.body["recoveryCodesLeft"] != float64(9) {
		t.Fatalf("factors: %d %v", status.status, status.body)
	}
	if r := c.do("POST", "/v1/me:enrollTotp", me, confirm); reason(r) != "TWO_FACTOR_ALREADY_ON" {
		t.Fatalf("enrolling again: %d %v", r.status, r.body)
	}

	// The operator helps one who lost both.
	if r := c.do("POST", "/v1/apps/"+appID+"/users/"+userID+":resetFactors", admin(), `{}`); r.status != http.StatusOK {
		t.Fatalf("reset: %d %v", r.status, r.body)
	}
	if r := login(); r.body["accessToken"] == "" || r.body["secondFactor"] != nil {
		t.Fatalf("after the reset: %d %v", r.status, r.body)
	}
	if r := c.do("POST", "/v1/me:disableTotp", me, confirm); reason(r) != "TWO_FACTOR_OFF" {
		t.Fatalf("turning off what is off: %d %v", r.status, r.body)
	}

	values := []string{text, spare, encryption}
	for _, code := range recovery {
		values = append(values, code.(string))
	}
	h.secretsStayOutOfLogs(t, values...)
}

// Without a key ward keeps no secrets, and says so.
func TestSecondFactorNeedsAKey(t *testing.T) {
	h := start(t)
	c := h.c
	created := c.do("POST", "/v1/apps", admin(), `{"name":"Shop"}`)
	appID, _ := created.body["appId"].(string)
	app := map[string]string{rpc.AppHeader: appID}
	c.do("POST", "/v1/apps/"+appID+"/users", admin(), `{"username":"ada","passwordHash":"`+bcryptOf(t, password)+`"}`)
	in := c.do("POST", "/v1/sessions:login", app, `{"identifier":"ada","password":"`+password+`"}`)
	access, _ := in.body["accessToken"].(string)
	me := map[string]string{rpc.AppHeader: appID, "Authorization": "Bearer " + access}
	if r := c.do("POST", "/v1/me:enrollTotp", me, `{"password":"`+password+`"}`); reason(r) != "TWO_FACTOR_UNAVAILABLE" {
		t.Fatalf("enroll: %d %v", r.status, r.body)
	}
}

// bcryptOf hashes a password as a system that accounts move from might.
func bcryptOf(t *testing.T, password string) string {
	t.Helper()
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.MinCost)
	if err != nil {
		t.Fatal(err)
	}
	return string(hash)
}
