package gateway

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"
	"uuid"

	"github.com/luminyra/ward/internal/port/rpc"
)

// echo stands in for the gateway: it answers with Tokens, refusing the
// refresh token "bad" with 401, and records the request body it got.
type echo struct{ body map[string]any }

func (e *echo) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	e.body = nil
	if err := json.NewDecoder(r.Body).Decode(&e.body); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	if e.body["refreshToken"] == "bad" {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = io.WriteString(w, `{"code":"UNAUTHENTICATED"}`)
		return
	}
	expires := time.Now().Add(time.Hour).UTC().Format(time.RFC3339Nano)
	_, _ = io.WriteString(w, `{"accessToken":"jwt","refreshToken":"rt-new","refreshTokenExpireTime":"`+expires+`"}`)
}

func TestSessionCookies(t *testing.T) {
	appID := uuid.NewV7()
	name := CookieName(appID)
	next := &echo{}
	handler := SessionCookies(next)
	send := func(path, body string, headers map[string]string, cookie string) *httptest.ResponseRecorder {
		r := httptest.NewRequestWithContext(t.Context(), http.MethodPost, path, strings.NewReader(body))
		r.Header.Set(rpc.AppHeader, appID.String())
		for k, v := range headers {
			r.Header.Set(k, v)
		}
		if cookie != "" {
			r.AddCookie(&http.Cookie{Name: name, Value: cookie})
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		return w
	}
	cookieOf := func(w *httptest.ResponseRecorder) *http.Cookie {
		for _, c := range w.Result().Cookies() {
			if c.Name == name {
				return c
			}
		}
		return nil
	}

	// Login moves the token into an HttpOnly cookie.
	w := send(loginPath, `{"email":"a","password":"b"}`, nil, "")
	c := cookieOf(w)
	if c == nil || c.Value != "rt-new" || !c.HttpOnly || !c.Secure || c.SameSite != http.SameSiteStrictMode || c.Path != "/" ||
		c.MaxAge < 3500 || c.MaxAge > 3600 {
		t.Fatalf("login cookie: %+v", c)
	}
	var body map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil || body["refreshToken"] != nil || body["accessToken"] != "jwt" {
		t.Fatalf("login body: %s", w.Body)
	}
	if w.Header().Get("Content-Length") != strconv.Itoa(w.Body.Len()) {
		t.Fatal("Content-Length does not match the rewritten body")
	}

	// Refresh reads the cookie when the body has no token.
	if w := send(refreshPath, ``, nil, "rt-old"); next.body["refreshToken"] != "rt-old" || cookieOf(w).Value != "rt-new" {
		t.Fatalf("refresh sent %v", next.body)
	}
	if send(refreshPath, `{"refreshToken":"explicit"}`, nil, "rt-old"); next.body["refreshToken"] != "explicit" {
		t.Fatal("the cookie overrode an explicit token")
	}
	// A rejected refresh and a logout clear the cookie.
	for _, path := range []string{refreshPath, logoutPath} {
		token := "bad"
		if path == logoutPath {
			token = "rt-old"
		}
		w := send(path, `{}`, nil, token)
		if c := cookieOf(w); c == nil || c.MaxAge >= 0 {
			t.Errorf("%s did not clear the cookie: %+v", path, c)
		}
	}
	if w := send(refreshPath, `[1]`, nil, ""); w.Code != http.StatusBadRequest || !isProblem(w, "INVALID_BODY") {
		t.Fatalf("a non-object body got %d %s", w.Code, w.Body.String())
	}

	// Backends, other paths and other methods pass through untouched.
	for name, w := range map[string]*httptest.ResponseRecorder{
		"backend":    send(loginPath, `{}`, map[string]string{"Authorization": "Bearer sk_x"}, ""),
		"other path": send("/v1/users:register", `{}`, nil, ""),
	} {
		if cookieOf(w) != nil || !strings.Contains(w.Body.String(), "rt-new") {
			t.Errorf("%s was rewritten", name)
		}
	}
	r := httptest.NewRequestWithContext(t.Context(), http.MethodPost, loginPath, strings.NewReader(`{}`))
	r.Header.Set(rpc.AppHeader, "not-a-uuid")
	w = httptest.NewRecorder()
	handler.ServeHTTP(w, r)
	if cookieOf(w) != nil || !strings.Contains(w.Body.String(), "rt-new") {
		t.Fatal("a request for a malformed app was rewritten")
	}
}

func TestMoveTokenToCookieKeepsOddBodies(t *testing.T) {
	for _, body := range []string{`not json`, `{"accessToken":"jwt"}`} {
		w := httptest.NewRecorder()
		if got := moveTokenToCookie(w, "c", []byte(body)); string(got) != body || len(w.Result().Cookies()) != 0 {
			t.Errorf("%s was changed", body)
		}
	}
	rec := &recorder{header: http.Header{}, status: http.StatusOK}
	rec.WriteHeader(http.StatusTeapot)
	rec.WriteHeader(http.StatusOK)
	if rec.status != http.StatusTeapot {
		t.Fatal("the first status was not kept")
	}
}

func TestSessionPaths(t *testing.T) {
	if loginPath != "/v1/sessions:login" || refreshPath != "/v1/sessions:refresh" || logoutPath != "/v1/sessions:logout" {
		t.Fatalf("paths %q %q %q", loginPath, refreshPath, logoutPath)
	}
	defer func() {
		if r := recover(); r != "gateway: session.proto has no POST binding for Missing" {
			t.Fatal("a method without a binding has a path")
		}
	}()
	sessionPath("Missing")
}
