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
	"slices"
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
			Picture                    string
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

// verify checks that d carries a signature made with secret, among those
// of the webhook's other secrets.
func verify(t *testing.T, d delivery, secret string) {
	t.Helper()
	key, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(secret, "whsec_"))
	if err != nil {
		t.Fatal(err)
	}
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(d.id + "." + d.timestamp + "." + string(d.body)))
	if want := "v1," + base64.StdEncoding.EncodeToString(mac.Sum(nil)); !slices.Contains(strings.Fields(d.signature), want) {
		t.Fatalf("signature %q, want %q", d.signature, want)
	}
}

func anyNext(t *testing.T, got <-chan delivery, secret string) news {
	t.Helper()
	select {
	case d := <-got:
		verify(t, d, secret)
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

// createWebhook subscribes url to the events of app, of the types that
// eventTypes lists in JSON, or every type when it is empty, and returns
// the webhook's secret.
func createWebhook(t *testing.T, c client, appID, url, eventTypes string) string {
	t.Helper()
	body := `{"url":"` + url + `","enabled":true}`
	if eventTypes != "" {
		body = `{"url":"` + url + `","enabled":true,"eventTypes":` + eventTypes + `}`
	}
	r := c.do("POST", "/v1/apps/"+appID+"/webhooks", admin(), body)
	secret, _ := r.body["secret"].(string)
	if r.status != http.StatusOK || !strings.HasPrefix(secret, "whsec_") {
		t.Fatalf("create webhook: %d %v", r.status, r.body)
	}
	return secret
}

func TestImportedUsersAndWebhooks(t *testing.T) {
	t.Parallel()
	h := start(t)
	c := h.c
	appID, _ := c.do("POST", "/v1/apps", admin(), `{"name":"Shop"}`).body["appId"].(string)
	c.do("POST", "/v1/apps/"+appID+":setAllowedOrigins", admin(), `{"allowedOrigins":["`+appOrigin+`"]}`)
	c.do("POST", "/v1/apps/"+appID+":setEmailLinks", admin(), `{"resetPasswordUrl":"https://app.example.com/reset"}`)
	url, got := receiver(t)
	secret := createWebhook(t, c, appID, url, "")
	list := c.do("GET", "/v1/apps/"+appID+"/webhooks", admin(), "")
	hooks, _ := list.body["webhooks"].([]any)
	if len(hooks) != 1 || hooks[0].(map[string]any)["url"] != url || hooks[0].(map[string]any)["secret"] != nil {
		t.Fatalf("list webhooks: %v", list.body)
	}
	hookID, _ := hooks[0].(map[string]any)["webhookId"].(string)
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
	if n := next(t, got, secret); n.Type != "user.deleted" || n.Data.User.UserID != userID || n.Data.User.Email+n.Data.User.Username+n.Data.User.DisplayName+n.Data.User.Phone+n.Data.User.Picture != "" {
		t.Fatalf("deleted: %+v", n)
	}
	c.do("POST", users+"/"+bobID+":delete", admin(), `{}`)
	if n := next(t, got, secret); n.Type != "user.deleted" || n.Data.User.UserID != bobID {
		t.Fatalf("deleted: %+v", n)
	}

	// Removed, the webhook hears no more, and nothing is left to send.
	if r := c.do("DELETE", "/v1/apps/"+appID+"/webhooks/"+hookID, admin(), ""); r.status != http.StatusOK {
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

// An app has several webhooks, each with the event types it takes, which
// the operator lists, changes, rotates the secret of, turns off and
// deletes; the operator's own webhook from the configuration takes the
// events of every app. Every copy of an event has the same ID. A webhook
// that is not enabled hears nothing, and one of the configuration is not
// even checked.
func TestWebhookSubscriptions(t *testing.T) {
	t.Parallel()
	auditURL, audit := receiver(t)
	staleURL, stale := receiver(t)
	const auditSecret = "whsec_YXVkaXRhdWRpdGF1ZGl0YXVkaXRhdWRpdGF1ZGl0"
	h := start(t, `[[webhooks]]
name = "audit"
url = "`+auditURL+`"
secrets = ["`+auditSecret+`"]
event_types = ["user.deleted", "app.deleted"]
enabled = true

[[webhooks]]
name = "stale"
url = "`+staleURL+`"
secrets = ["whsec_short"]
`)
	c := h.c
	appID, _ := c.do("POST", "/v1/apps", admin(), `{"name":"Shop"}`).body["appId"].(string)
	users := "/v1/apps/" + appID + "/users"
	hooks := "/v1/apps/" + appID + "/webhooks"

	for _, bad := range []string{`{"url":"ftp://example.com/hooks"}`, `{"url":"https://example.com/hooks","eventTypes":["user.*.x"]}`} {
		if r := c.do("POST", hooks, admin(), bad); r.status != http.StatusBadRequest {
			t.Fatalf("%s: %d %v", bad, r.status, r.body)
		}
	}
	allURL, all := receiver(t)
	allSecret := createWebhook(t, c, appID, allURL, "")
	deletedURL, deleted := receiver(t)
	created := c.do("POST", hooks, admin(), `{"url":"`+deletedURL+`","eventTypes":["user.deleted"],"description":"deletions","enabled":true}`)
	deletedSecret, _ := created.body["secret"].(string)
	webhook, _ := created.body["webhook"].(map[string]any)
	deletedID, _ := webhook["webhookId"].(string)
	if created.status != http.StatusOK || webhook["description"] != "deletions" || webhook["enabled"] != true || !slices.Equal(anyStrings(webhook["eventTypes"]), []string{"user.deleted"}) {
		t.Fatalf("create: %d %v", created.status, created.body)
	}
	idleURL, idle := receiver(t)
	if r := c.do("POST", hooks, admin(), `{"url":"`+idleURL+`"}`); r.status != http.StatusOK {
		t.Fatalf("create idle: %d %v", r.status, r.body)
	} else if w, _ := r.body["webhook"].(map[string]any); w["enabled"] == true {
		t.Fatalf("created enabled: %v", r.body)
	}
	listed, _ := c.do("GET", hooks, admin(), "").body["webhooks"].([]any)
	if len(listed) != 3 {
		t.Fatalf("listed %v", listed)
	}
	// Oldest first: the webhook of every type, then deletions, then idle.
	allID, _ := listed[0].(map[string]any)["webhookId"].(string)
	if id, _ := listed[1].(map[string]any)["webhookId"].(string); id != deletedID {
		t.Fatalf("listed %v", listed)
	}

	// user.created goes to the webhook of every type alone.
	ada, _ := c.do("POST", users, admin(), `{"email":"ada@example.test"}`).body["userId"].(string)
	if n := next(t, all, allSecret); n.Type != "user.created" || n.Data.User.UserID != ada {
		t.Fatalf("created: %+v", n)
	}

	// Widened to user.*, the second webhook hears the next change too,
	// under the same ID.
	updated := c.do("PATCH", hooks+"/"+deletedID, admin(), `{"eventTypes":{"patterns":["user.*"]}}`)
	if updated.status != http.StatusOK || !slices.Equal(anyStrings(updated.body["eventTypes"]), []string{"user.*"}) || updated.body["description"] != "deletions" {
		t.Fatalf("update: %d %v", updated.status, updated.body)
	}
	c.do("POST", users+"/"+ada+":disable", admin(), `{}`)
	first, second := waitFor(t, all, "user.updated"), waitFor(t, deleted, "user.updated")
	verify(t, first, allSecret)
	verify(t, second, deletedSecret)
	if first.id == "" || first.id != second.id {
		t.Fatalf("webhook IDs %q and %q", first.id, second.id)
	}

	// A rotated secret signs next to the old one for a day.
	rotated := c.do("POST", hooks+"/"+allID+":rotateSecret", admin(), `{}`)
	newSecret, _ := rotated.body["secret"].(string)
	if rotated.status != http.StatusOK || !strings.HasPrefix(newSecret, "whsec_") || newSecret == allSecret {
		t.Fatalf("rotate: %d %v", rotated.status, rotated.body)
	}
	if got := c.do("GET", hooks+"/"+allID, admin(), ""); got.body["previousSecretExpireTime"] == nil || got.body["secret"] != nil {
		t.Fatalf("get: %v", got.body)
	}
	c.do("POST", users+"/"+ada+":enable", admin(), `{}`)
	d := waitFor(t, all, "user.updated")
	verify(t, d, allSecret)
	verify(t, d, newSecret)
	waitFor(t, deleted, "user.updated")

	// Turned off, a webhook hears nothing; the operator's hears deletions
	// of every app.
	if r := c.do("PATCH", hooks+"/"+allID, admin(), `{"enabled":false}`); r.status != http.StatusOK || r.body["enabled"] == true {
		t.Fatalf("disable: %d %v", r.status, r.body)
	}
	c.do("POST", users+"/"+ada+":delete", admin(), `{}`)
	if n := next(t, deleted, deletedSecret); n.Type != "user.deleted" || n.Data.User.UserID != ada {
		t.Fatalf("deleted: %+v", n)
	}
	if n := next(t, audit, auditSecret); n.Type != "user.deleted" || n.Data.AppID != appID {
		t.Fatalf("audit: %+v", n)
	}
	select {
	case d := <-all:
		t.Fatalf("a disabled webhook got %s", d.body)
	case d := <-idle:
		t.Fatalf("a webhook never enabled got %s", d.body)
	case d := <-stale:
		t.Fatalf("a webhook of the configuration that is not enabled got %s", d.body)
	case <-time.After(2 * time.Second):
	}

	if r := c.do("DELETE", hooks+"/"+deletedID, admin(), ""); r.status != http.StatusOK {
		t.Fatalf("delete: %d %v", r.status, r.body)
	}
	if r := c.do("GET", hooks+"/"+deletedID, admin(), ""); r.status != http.StatusNotFound || reason(r) != "WEBHOOK_NOT_FOUND" {
		t.Fatalf("get deleted: %d %v", r.status, r.body)
	}
	if r := c.do("GET", "/v1/apps/"+appID+"/webhooks/nope", admin(), ""); r.status != http.StatusNotFound {
		t.Fatalf("get malformed: %d %v", r.status, r.body)
	}

	// Of the app itself only the operator's webhook can hear.
	if r := c.do("PATCH", hooks+"/"+allID, admin(), `{"enabled":true}`); r.status != http.StatusOK {
		t.Fatalf("enable: %d %v", r.status, r.body)
	}
	if r := c.do("POST", "/v1/apps/"+appID+":delete", admin(), `{"confirmName":"Shop"}`); r.status != http.StatusOK {
		t.Fatalf("delete app: %d %v", r.status, r.body)
	}
	if n := nextOf(t, audit, auditSecret, "app."); n.Type != "app.deleted" || n.Data.AppID != appID {
		t.Fatalf("audit: %+v", n)
	}
	select {
	case d := <-all:
		t.Fatalf("a webhook of the deleted app got %s", d.body)
	case <-time.After(time.Second):
	}
	h.secretsStayOutOfLogs(t, allSecret, newSecret, deletedSecret, auditSecret)
}

// waitFor returns the next delivery of type kind from got, skipping others.
func waitFor(t *testing.T, got <-chan delivery, kind string) delivery {
	t.Helper()
	for {
		select {
		case d := <-got:
			var n news
			if err := json.Unmarshal(d.body, &n); err != nil {
				t.Fatal(err)
			}
			if n.Type == kind {
				return d
			}
		case <-time.After(30 * time.Second):
			t.Fatalf("no %s arrived", kind)
		}
	}
}

// anyStrings returns the strings of a JSON array.
func anyStrings(v any) []string {
	var out []string
	for _, s := range v.([]any) {
		out = append(out, s.(string))
	}
	return out
}
