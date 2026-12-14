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
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/crypto/bcrypt"
)

type delivery struct {
	id, timestamp, signature string
	body                     []byte
}

type news struct {
	Type string
	Data struct {
		AppID string
		User  struct {
			UserID, Email, DisplayName string
			Username, Phone            string
			EmailVerified, Disabled    bool
		}
		// The fields of session.ended and session.push_tokens_changed.
		UserID, SessionID, Reason string
		Device                    struct{ DeviceID, Platform string }
		Providers                 []string
	}
}

// receiver is an app's backend taking webhooks. It refuses the first one.
func receiver(t *testing.T) (string, <-chan delivery) {
	t.Helper()
	got := make(chan delivery, 100)
	var refused atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		if !refused.Swap(true) {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		got <- delivery{r.Header.Get("Webhook-Id"), r.Header.Get("Webhook-Timestamp"), r.Header.Get("Webhook-Signature"), body}
	}))
	t.Cleanup(server.Close)
	return server.URL + "/hooks", got
}

// next waits for a webhook about a user, skipping those of sessions, checks
// its signature and returns it.
func next(t *testing.T, got <-chan delivery, secret string) news {
	t.Helper()
	return nextOf(t, got, secret, "user.")
}

// nextOf waits for a webhook whose type has the prefix, skipping others,
// checks its signature and returns it.
func nextOf(t *testing.T, got <-chan delivery, secret, prefix string) news {
	t.Helper()
	for {
		if n := anyNext(t, got, secret); strings.HasPrefix(n.Type, prefix) {
			return n
		}
	}
}

func anyNext(t *testing.T, got <-chan delivery, secret string) news {
	t.Helper()
	select {
	case d := <-got:
		key, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(secret, "whsec_"))
		if err != nil {
			t.Fatal(err)
		}
		mac := hmac.New(sha256.New, key)
		mac.Write([]byte(d.id + "." + d.timestamp + "." + string(d.body)))
		if want := "v1," + base64.StdEncoding.EncodeToString(mac.Sum(nil)); d.signature != want {
			t.Fatalf("signature %q, want %q", d.signature, want)
		}
		var n news
		if err := json.Unmarshal(d.body, &n); err != nil {
			t.Fatal(err)
		}
		return n
	case <-time.After(30 * time.Second):
		t.Fatal("no webhook arrived")
		return news{}
	}
}

func TestImportedUsersAndWebhooks(t *testing.T) {
	h := start(t)
	c := h.c
	appID, _ := c.do("POST", "/v1/apps", admin(), `{"name":"Shop"}`).body["appId"].(string)
	c.do("POST", "/v1/apps/"+appID+":setAllowedOrigins", admin(), `{"allowedOrigins":["`+appOrigin+`"]}`)
	c.do("POST", "/v1/apps/"+appID+":setEmailLinks", admin(), `{"resetPasswordUrl":"https://app.example.com/reset"}`)
	url, got := receiver(t)
	set := c.do("POST", "/v1/apps/"+appID+":setWebhook", admin(), `{"url":"`+url+`"}`)
	secret, _ := set.body["secret"].(string)
	if set.status != http.StatusOK || !strings.HasPrefix(secret, "whsec_") {
		t.Fatalf("set webhook: %d %v", set.status, set.body)
	}
	if a := c.do("GET", "/v1/apps/"+appID, admin(), ""); a.body["webhookUrl"] != url || a.body["secret"] != nil {
		t.Fatalf("get app: %v", a.body)
	}
	browser := map[string]string{"Origin": appOrigin, "X-Ward-App": appID}

	// A user moved with a bcrypt hash signs in with the password they had.
	// The first webhook is refused and tried again.
	hash, err := bcrypt.GenerateFromPassword([]byte("short old one"), bcrypt.MinCost)
	if err != nil {
		t.Fatal(err)
	}
	users := "/v1/apps/" + appID + "/users"
	created := c.do("POST", users, admin(), `{"email":"ada@example.test","displayName":"Ada","emailVerified":true,"passwordHash":"`+string(hash)+`"}`)
	userID, _ := created.body["userId"].(string)
	if created.status != http.StatusOK || !isUUID(userID) || created.body["emailVerified"] != true {
		t.Fatalf("create: %d %v", created.status, created.body)
	}
	n := next(t, got, secret)
	if n.Type != "user.created" || n.Data.AppID != appID || n.Data.User.UserID != userID ||
		n.Data.User.Email != "ada@example.test" || n.Data.User.DisplayName != "Ada" || !n.Data.User.EmailVerified {
		t.Fatalf("created: %+v", n)
	}
	if again := c.do("POST", users, admin(), `{"email":"Ada@example.test"}`); again.status != http.StatusConflict || reason(again) != "EMAIL_TAKEN" {
		t.Fatalf("a taken address: %d %v", again.status, again.body)
	}
	if bad := c.do("POST", users, admin(), `{"email":"cat@example.test","passwordHash":"md5"}`); bad.status != http.StatusBadRequest {
		t.Fatalf("a foreign hash: %d %v", bad.status, bad.body)
	}
	// The first sign-in replaces the hash, which is no news; the second
	// checks the new one.
	signIn(t, h, appID, "ada@example.test", "short old one")
	signIn(t, h, appID, "ada@example.test", "short old one")

	// A user moved without a password sets one by resetting it, which proves
	// the address.
	bare := c.do("POST", users, admin(), `{"email":"bob@example.test"}`)
	bobID, _ := bare.body["userId"].(string)
	if n := next(t, got, secret); n.Type != "user.created" || n.Data.User.UserID != bobID || n.Data.User.EmailVerified {
		t.Fatalf("created: %+v", n)
	}
	if r := c.do("POST", "/v1/sessions:login", browser, `{"identifier":"bob@example.test","password":"`+password+`"}`); reason(r) != "INVALID_LOGIN" {
		t.Fatalf("sign in without a password: %d %v", r.status, r.body)
	}
	c.do("POST", "/v1/users:requestPasswordReset", browser, `{"email":"bob@example.test"}`)
	reset := linkToken(t, h.waitMail(t, "bob@example.test", "Reset your"), "https://app.example.com/reset")
	if r := c.do("POST", "/v1/users:resetPassword", browser, `{"token":"`+reset+`","password":"`+password+`"}`); r.status != http.StatusOK {
		t.Fatalf("reset: %d %v", r.status, r.body)
	}
	if n := next(t, got, secret); n.Type != "user.updated" || n.Data.User.UserID != bobID || !n.Data.User.EmailVerified {
		t.Fatalf("verified by reset: %+v", n)
	}
	signIn(t, h, appID, "bob@example.test", password)

	// What the operator and the user change is told of; nothing else is.
	c.do("POST", users+"/"+userID+":disable", admin(), `{}`)
	if n := next(t, got, secret); n.Type != "user.updated" || n.Data.User.UserID != userID || !n.Data.User.Disabled {
		t.Fatalf("disabled: %+v", n)
	}
	c.do("POST", users+"/"+userID+":disable", admin(), `{}`)
	c.do("POST", users+"/"+userID+":enable", admin(), `{}`)
	if n := next(t, got, secret); n.Type != "user.updated" || n.Data.User.Disabled {
		t.Fatalf("enabled: %+v", n)
	}
	laptop, _ := signIn(t, h, appID, "ada@example.test", "short old one")
	if r := c.do("POST", "/v1/me:update", laptop, `{"displayName":"Countess"}`); r.status != http.StatusOK {
		t.Fatalf("rename: %d %v", r.status, r.body)
	}
	if n := next(t, got, secret); n.Type != "user.updated" || n.Data.User.DisplayName != "Countess" {
		t.Fatalf("renamed: %+v", n)
	}
	if r := c.do("POST", "/v1/me:delete", laptop, `{"password":"short old one"}`); r.status != http.StatusOK {
		t.Fatalf("delete: %d %v", r.status, r.body)
	}
	if n := next(t, got, secret); n.Type != "user.deleted" || n.Data.User.UserID != userID || n.Data.User.Email != "ada@example.test" {
		t.Fatalf("deleted: %+v", n)
	}
	c.do("POST", users+"/"+bobID+":delete", admin(), `{}`)
	if n := next(t, got, secret); n.Type != "user.deleted" || n.Data.User.UserID != bobID {
		t.Fatalf("deleted: %+v", n)
	}

	// Removed, the webhook hears no more, and nothing is left to send.
	if r := c.do("POST", "/v1/apps/"+appID+":setWebhook", admin(), `{"url":""}`); r.status != http.StatusOK {
		t.Fatalf("remove webhook: %d %v", r.status, r.body)
	}
	c.do("POST", users, admin(), `{"email":"cat@example.test"}`)
	select {
	case d := <-got:
		t.Fatalf("got %s", d.body)
	case <-time.After(3 * time.Second):
	}
	h.secretsStayOutOfLogs(t, secret, "short old one", string(hash))
}
