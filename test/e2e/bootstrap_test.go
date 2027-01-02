//go:build integration

package e2e

import (
	"errors"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/luminyra/cask/casktest"
	"github.com/luminyra/ioc"
	"github.com/luminyra/ward/internal/application/bootstrap"
	"github.com/luminyra/ward/internal/domain/app"
	"github.com/luminyra/ward/internal/ward"
)

const consoleURL = "https://console.example.com"

var tokenField = regexp.MustCompile(`name="token" value="([^"]+)"`)

// bootstrapWard does what the bootstrap command does on the database.
func bootstrapWard(t *testing.T, dsn string, r bootstrap.Request) (bootstrap.Result, error) {
	t.Helper()
	logs := &syncBuffer{}
	cfg := loadConfig(t, issuer, dsn, "127.0.0.1:25")
	c := ioc.New()
	ward.Register(c, cfg, ward.NewLogger(cfg.Log, logs))
	defer func() {
		if err := c.Close(t.Context()); err != nil {
			t.Error(err)
		}
	}()
	done, err := ward.Bootstrap(t.Context(), c, r)
	if done.Password != "" && strings.Contains(logs.String(), done.Password) {
		t.Error("the password was logged")
	}
	return done, err
}

// chooseOwn signs in with a temporary password, sets own in its place, and
// returns the console's access token.
func chooseOwn(t *testing.T, h *harness, console oidcClient, given, own string) string {
	t.Helper()
	b := newBrowser(h)
	login := b.send(console.authorize(), nil).location(t).String()
	page := b.send(login, passwordForm("root", given))
	page.shows(t, http.StatusOK, "This password was given to you")
	found := tokenField.FindStringSubmatch(page.text)
	if found == nil || len(b.cookies) != 0 {
		t.Fatalf("no token, or signed on with a temporary password: %v %s", b.cookies, page.text)
	}
	choose := func(password, repeat string) pageResponse {
		return b.send(login, url.Values{"action": {"own_password"}, "identifier": {"root"}, "token": {found[1]}, "password": {password}, "repeat_password": {repeat}})
	}
	choose(own, "something else").shows(t, http.StatusBadRequest, "do not match", found[1])
	choose(given, given).shows(t, http.StatusBadRequest, "must differ from the temporary password", found[1])
	choose(own, own).shows(t, http.StatusOK, "Your password is set", `value="root"`)
	choose(own, own).shows(t, http.StatusBadRequest, "Invalid or expired link", `value="password"`)

	b.send(login, passwordForm("root", given)).shows(t, http.StatusUnauthorized, "Wrong account or password")
	back := b.send(login, passwordForm("root", own)).location(t).String()
	code := codeOf(t, b.send(back, nil), console)
	token, _ := b.send("/oauth2/token", console.exchange(code), "Origin", consoleURL).json(t)["access_token"].(string)
	if token == "" {
		t.Fatal("no access token")
	}
	return token
}

// ward bootstrap makes an empty database a ward that its administrator signs
// in to, and lets nobody lock it.
func TestBootstrap(t *testing.T) {
	t.Parallel()
	dsn := casktest.URL(t, "WARD_TEST_DATABASE_URL")
	request := bootstrap.Request{ConsoleURL: consoleURL, Username: "root"}
	first, err := bootstrapWard(t, dsn, request)
	if err != nil || first.Password == "" || first.Username != "root" {
		t.Fatalf("bootstrap: %+v, %v", first, err)
	}
	if again, err := bootstrapWard(t, dsn, request); err != nil || again.Password != "" || again.ClientID != first.ClientID {
		t.Fatalf("again: %+v, %v", again, err)
	}

	h := startReplica(t, issuer, dsn)
	c := h.c
	consoleID := first.ClientID.String()
	console := oidcClient{id: consoleID, redirect: consoleURL + "/", verifier: strings.Repeat("v", 50)}
	origin := map[string]string{"X-Ward-App": consoleID, "Origin": consoleURL}
	if r := c.do("POST", "/v1/sessions:login", origin, `{"identifier":"root","password":"`+first.Password+`"}`); r.status != http.StatusBadRequest || reason(r) != "PASSWORD_CHANGE_REQUIRED" {
		t.Fatalf("temporary password over the API: %d %v", r.status, r.body)
	}
	if r := c.do("POST", "/v1/users:register", origin, `{"username":"mallory","password":"`+password+`"}`); r.status != http.StatusBadRequest {
		t.Fatalf("a stranger signed up: %d %v", r.status, r.body)
	}
	root := with(origin, "Authorization", "Bearer "+chooseOwn(t, h, console, first.Password, "a password of my own"))
	if r := c.do("GET", "/v1/apps", root, ""); r.status != http.StatusOK {
		t.Fatalf("the administrator: %d %v", r.status, r.body)
	}

	// Nobody can lock ward, not even the admin token.
	forConsole := with(root, "X-Ward-For-App", consoleID)
	found := c.do("GET", "/v1/apps/"+consoleID+"/users?identifier=root", root, "")
	rootID := found.body["users"].([]any)[0].(map[string]any)["userId"].(string)
	usersPath := "/v1/apps/" + consoleID + "/users"
	refuse := func(what string, r response, want string) {
		t.Helper()
		if r.status != http.StatusBadRequest || reason(r) != want {
			t.Errorf("%s: %d %v", what, r.status, r.body)
		}
	}
	refuse("delete the app", c.do("POST", "/v1/apps/"+consoleID+":delete", admin(), `{"confirmName":"ward"}`), "CONSOLE_APP")
	refuse("take the role", c.do("POST", "/v1/users/"+rootID+":setRoles", forConsole, `{"roles":["editor"]}`), "LAST_ADMINISTRATOR")
	refuse("disable", c.do("POST", usersPath+"/"+rootID+":disable", admin(), `{}`), "LAST_ADMINISTRATOR")
	refuse("delete", c.do("POST", usersPath+"/"+rootID+":delete", admin(), `{}`), "LAST_ADMINISTRATOR")
	refuse("delete their own", c.do("POST", "/v1/me:delete", root, `{"password":"a password of my own"}`), "LAST_ADMINISTRATOR")

	// With a second administrator, the first may go.
	ada, _ := c.do("POST", usersPath, root, `{"username":"ada","password":"`+password+`"}`).body["userId"].(string)
	if r := c.do("POST", "/v1/users/"+ada+":setRoles", forConsole, `{"roles":["ward.admin"]}`); r.status != http.StatusOK {
		t.Fatalf("a second administrator: %d %v", r.status, r.body)
	}
	if r := c.do("POST", usersPath+"/"+rootID+":disable", admin(), `{}`); r.status != http.StatusOK {
		t.Fatalf("disable the first: %d %v", r.status, r.body)
	}
	refuse("disable the one left", c.do("POST", usersPath+"/"+ada+":disable", admin(), `{}`), "LAST_ADMINISTRATOR")

	// Bootstrap brings the first back only when asked to.
	if _, err := bootstrapWard(t, dsn, request); !errors.Is(err, bootstrap.ErrDisabled) {
		t.Fatalf("a disabled administrator: %v", err)
	}
	request.Recover = true
	recovered, err := bootstrapWard(t, dsn, request)
	if err != nil || recovered.Password == "" || recovered.Password == first.Password {
		t.Fatalf("recover: %+v, %v", recovered, err)
	}
	root = with(origin, "Authorization", "Bearer "+chooseOwn(t, h, console, recovered.Password, "another password of mine"))
	if r := c.do("GET", "/v1/apps", root, ""); r.status != http.StatusOK {
		t.Fatalf("recovered: %d %v", r.status, r.body)
	}
	h.secretsStayOutOfLogs(t, first.Password, recovered.Password)
}

// Two administrators who disable each other at once leave one of them.
func TestAdministratorsCannotRemoveEachOther(t *testing.T) {
	t.Parallel()
	dsn := casktest.URL(t, "WARD_TEST_DATABASE_URL")
	for _, name := range []string{"root", "ada"} {
		if _, err := bootstrapWard(t, dsn, bootstrap.Request{ConsoleURL: consoleURL, Username: name}); err != nil {
			t.Fatal(err)
		}
	}
	c := startReplica(t, issuer, dsn).c
	path := "/v1/apps/" + app.ConsoleID.String() + "/users"
	users, _ := c.do("GET", path, admin(), "").body["users"].([]any)
	if len(users) != 2 {
		t.Fatalf("%d administrators", len(users))
	}
	for range 10 {
		var refused atomic.Int32
		var both sync.WaitGroup
		for _, u := range users {
			id := u.(map[string]any)["userId"].(string)
			both.Go(func() {
				if r := c.do("POST", path+"/"+id+":disable", admin(), `{}`); reason(r) == "LAST_ADMINISTRATOR" {
					refused.Add(1)
				} else if r.status != http.StatusOK {
					t.Errorf("disable: %d %v", r.status, r.body)
				}
			})
		}
		both.Wait()
		if refused.Load() != 1 {
			t.Fatalf("%d refused, want 1", refused.Load())
		}
		for _, u := range users {
			c.do("POST", path+"/"+u.(map[string]any)["userId"].(string)+":enable", admin(), `{}`)
		}
	}
}
