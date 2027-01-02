//go:build integration

package e2e

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"regexp"
	"testing"
	"time"

	"github.com/luminyra/ward/internal/port/rpc"
	"golang.org/x/crypto/bcrypt"
)

var digits = regexp.MustCompile(`\d{6}`)

type text struct {
	Type string
	Data struct {
		AppID, AppName, To, Code, Purpose, Language string
		ExpireTime                                  time.Time
	}
}

// phoneCompany is the operator's endpoint that texts codes. It checks that
// ward signed each request with the secret.
func phoneCompany(t *testing.T, key []byte) (string, <-chan text) {
	t.Helper()
	got := make(chan text, 20)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		mac := hmac.New(sha256.New, key)
		mac.Write([]byte(r.Header.Get("Webhook-Id") + "." + r.Header.Get("Webhook-Timestamp") + "." + string(body)))
		var m text
		if r.Header.Get("Webhook-Signature") != "v1,"+base64.StdEncoding.EncodeToString(mac.Sum(nil)) || json.Unmarshal(body, &m) != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		got <- m
	}))
	t.Cleanup(server.Close)
	return server.URL + "/sms", got
}

func nextText(t *testing.T, got <-chan text) text {
	t.Helper()
	select {
	case m := <-got:
		return m
	case <-time.After(15 * time.Second):
		t.Fatal("no text message")
		return text{}
	}
}

// Signing in by codes mailed and texted: accounts are made on the first
// sign-in, a number is added to one, and proving an address takes it from
// whoever set a password on it without proving it.
func TestSignInByCode(t *testing.T) {
	t.Parallel()
	key := []byte("the secret shared with the phone company")
	url, texts := phoneCompany(t, key)
	secret := "whsec_" + base64.StdEncoding.EncodeToString(key)
	h := start(t, "[sms]\nenabled = true\nurl = \""+url+"\"\nsecret = \""+secret+"\"\n")
	c := h.c
	created := c.do("POST", "/v1/apps", admin(), `{"name":"Shop"}`)
	appID, _ := created.body["appId"].(string)
	app := map[string]string{rpc.AppHeader: appID}

	send := func(identifier string) response {
		return c.do("POST", "/v1/sessions:sendCode", app, `{"identifier":"`+identifier+`"}`)
	}
	enter := func(sent response, code string) response {
		id, _ := sent.body["challengeId"].(string)
		return c.do("POST", "/v1/sessions:signInWithCode", app, `{"challengeId":"`+id+`","code":"`+code+`"}`)
	}
	if r := send("ada@example.test"); reason(r) != "SIGN_IN_METHOD_OFF" {
		t.Fatalf("before codes are on: %d %v", r.status, r.body)
	}
	on := c.do("POST", "/v1/apps/"+appID+":setSignIn", admin(), `{"methods":["password","code"]}`)
	if methods, _ := on.body["signIn"].([]any); on.status != http.StatusOK || len(methods) != 2 {
		t.Fatalf("set sign in: %d %v", on.status, on.body)
	}

	if r := c.do("POST", "/v1/apps/"+appID+":setSignUp", admin(), `{"identifiers":["email","phone"]}`); r.status != http.StatusOK {
		t.Fatalf("set sign up: %d %v", r.status, r.body)
	}
	// The first sign-in makes the account; the browser gets its cookie.
	sent := send("ada@example.test")
	if sent.status != http.StatusOK || sent.body["expireTime"] == nil {
		t.Fatalf("send code: %d %v", sent.status, sent.body)
	}
	mailed := digits.FindString(h.waitMail(t, "ada@example.test", "Your Shop code").Text)
	if r := enter(sent, "wrong!"); reason(r) != "INVALID_CODE" {
		t.Fatalf("a wrong code: %d %v", r.status, r.body)
	}
	in := enter(sent, mailed)
	access, _ := in.body["accessToken"].(string)
	if in.status != http.StatusOK || access == "" || in.body["refreshToken"] != nil || cookie(in, "__Host-ward_rt_"+appID) == nil {
		t.Fatalf("sign in: %d %v", in.status, in.body)
	}
	if claims := claimsOf(t, access); claims["email"] != "ada@example.test" || claims["email_verified"] != true {
		t.Fatalf("claims %v", claims)
	}
	if r := enter(sent, mailed); reason(r) != "INVALID_CODE" {
		t.Fatalf("a code used twice: %d %v", r.status, r.body)
	}

	// Without a password, adding a number takes no more than the code.
	me := map[string]string{rpc.AppHeader: appID, "Authorization": "Bearer " + access}
	change := c.do("POST", "/v1/me:changePhone", me, `{"phone":"+8613800138000"}`)
	if change.status != http.StatusOK {
		t.Fatalf("change phone: %d %v", change.status, change.body)
	}
	m := nextText(t, texts)
	if m.Type != "sms.code" || m.Data.To != "+8613800138000" || m.Data.AppID != appID || m.Data.AppName != "Shop" ||
		m.Data.Purpose != "change_phone" || m.Data.Language != "en" || time.Until(m.Data.ExpireTime) <= 0 {
		t.Fatalf("texted %+v", m)
	}
	challengeID, _ := change.body["challengeId"].(string)
	confirmed := c.do("POST", "/v1/me:confirmPhoneChange", me, `{"challengeId":"`+challengeID+`","code":"`+m.Data.Code+`"}`)
	if confirmed.status != http.StatusOK || confirmed.body["phone"] != "+8613800138000" || confirmed.body["phoneVerified"] != true {
		t.Fatalf("confirm: %d %v", confirmed.status, confirmed.body)
	}
	byText := send("+8613800138000")
	again := enter(byText, nextText(t, texts).Data.Code)
	if token, _ := again.body["accessToken"].(string); again.status != http.StatusOK || claimsOf(t, token)["sub"] != claimsOf(t, access)["sub"] {
		t.Fatalf("sign in by the number: %d %v", again.status, again.body)
	}

	// An account made for someone else's address, never proven, is theirs
	// once they prove it.
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.MinCost)
	if err != nil {
		t.Fatal(err)
	}
	if r := c.do("POST", "/v1/apps/"+appID+"/users", admin(), `{"email":"grace@example.test","passwordHash":"`+string(hash)+`"}`); r.status != http.StatusOK {
		t.Fatalf("create user: %d %v", r.status, r.body)
	}
	byPassword := func() response {
		return c.do("POST", "/v1/sessions:login", app, `{"identifier":"grace@example.test","password":"`+password+`"}`)
	}
	if r := byPassword(); r.status != http.StatusOK {
		t.Fatalf("sign in with the password: %d %v", r.status, r.body)
	}
	theirs := send("grace@example.test")
	code := digits.FindString(h.waitMail(t, "grace@example.test", "Your Shop code").Text)
	if r := enter(theirs, code); r.status != http.StatusOK {
		t.Fatalf("prove the address: %d %v", r.status, r.body)
	}
	if r := byPassword(); reason(r) != "INVALID_LOGIN" {
		t.Fatalf("the unproven password still works: %d %v", r.status, r.body)
	}
	// Six digits also turn up in times and IDs, so look for the codes as
	// whole words.
	h.secretsStayOutOfLogs(t, secret)
	for _, sent := range []string{mailed, m.Data.Code, code} {
		if regexp.MustCompile(`[" :=]` + sent + `[" ,}\\]`).MatchString(h.logs.String()) {
			t.Fatal("a code reached the logs")
		}
	}
}

// Someone who signs up with an address that is not theirs cannot give the
// account a way in of their own, and an app without passwords takes no
// registration with one.
func TestCodeSignInCannotBePreempted(t *testing.T) {
	t.Parallel()
	key := []byte("the secret shared with the phone company")
	url, texts := phoneCompany(t, key)
	h := start(t, "[sms]\nenabled = true\nurl = \""+url+"\"\nsecret = \"whsec_"+base64.StdEncoding.EncodeToString(key)+"\"\n")
	c := h.c
	created := c.do("POST", "/v1/apps", admin(), `{"name":"Shop"}`)
	appID, _ := created.body["appId"].(string)
	app := map[string]string{rpc.AppHeader: appID}
	set := func(path, body string) {
		t.Helper()
		if r := c.do("POST", "/v1/apps/"+appID+path, admin(), body); r.status != http.StatusOK {
			t.Fatalf("%s: %d %v", path, r.status, r.body)
		}
	}
	set(":setSignIn", `{"methods":["password","code"]}`)

	if r := c.do("POST", "/v1/users:register", app, `{"email":"victim@example.test","password":"`+password+`"}`); r.status != http.StatusOK {
		t.Fatalf("register: %d %v", r.status, r.body)
	}
	theirs := c.do("POST", "/v1/sessions:login", app, `{"identifier":"victim@example.test","password":"`+password+`"}`)
	access, _ := theirs.body["accessToken"].(string)
	me := map[string]string{rpc.AppHeader: appID, "Authorization": "Bearer " + access}
	if r := c.do("POST", "/v1/me:changePhone", me, `{"phone":"+8613900139000","password":"`+password+`"}`); reason(r) != "EMAIL_NOT_VERIFIED" {
		t.Fatalf("a number on an unproven account: %d %v", r.status, r.body)
	}
	select {
	case m := <-texts:
		t.Fatalf("texted %+v", m)
	case <-time.After(2 * time.Second):
	}

	if r := c.do("POST", "/v1/apps/"+appID+":setSignUp", admin(), `{"identifiers":["phone","username"]}`); r.status != http.StatusOK {
		t.Fatalf("set sign up: %d %v", r.status, r.body)
	}
	if r := c.do("POST", "/v1/apps/"+appID+":setSignIn", admin(), `{"methods":["password"]}`); r.status != http.StatusBadRequest {
		t.Fatalf("codes off with phone sign-up: %d %v", r.status, r.body)
	}
	set(":setSignUp", `{"identifiers":["email"]}`)
	set(":setSignIn", `{"methods":["code"]}`)
	if r := c.do("POST", "/v1/users:register", app, `{"email":"new@example.test","password":"`+password+`"}`); reason(r) != "SIGN_IN_METHOD_OFF" {
		t.Fatalf("register without passwords: %d %v", r.status, r.body)
	}
}
