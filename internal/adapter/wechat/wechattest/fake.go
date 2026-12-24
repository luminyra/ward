// Package wechattest is a fake of the parts of WeChat that ward signs users
// in with: the authorization pages of open.weixin.qq.com and the endpoints
// of api.weixin.qq.com that trade their codes. It is NOT WeChat: it asks no
// one to scan anything and keeps everything in memory. Tests use it in
// process; cmd/wechat-fake serves it for development.
package wechattest

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"html/template"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"
)

// App is a WeChat app the fake knows.
type App struct {
	Secret string
	// Platform is the WeChat Open Platform account the app is bound to, which
	// gives its users' unionids; empty gives none.
	Platform string
}

// Person is someone who signs in at the fake. Their openid in an app and
// their unionid on a platform are derived from User, so that they are the
// same each time.
type Person struct {
	User, Nickname string
	// Picture is the URL of their picture, if they have one.
	Picture string
	// NoUnionID has the fake hide the unionid, as WeChat does of an
	// snsapi_base sign-in of someone who never authorized the account.
	NoUnionID bool
}

// OpenID is the person's openid in the app.
func OpenID(appID, user string) string { return "o" + derive("openid", appID, user) }

// UnionID is the person's unionid on the platform.
func UnionID(platform, user string) string { return "u" + derive("unionid", platform, user) }

func derive(parts ...string) string {
	sum := sha256.Sum256([]byte(strings.Join(parts, "\x00")))
	return base64.RawURLEncoding.EncodeToString(sum[:])[:27]
}

// Fake is a fake WeChat. Its zero value is not usable: use New.
type Fake struct {
	mu     sync.Mutex
	apps   map[string]App
	codes  map[string]grant
	tokens map[string]grant
	// fail is the errcode the next API call answers with, if any.
	fail []int
	// Calls counts the calls of each API path.
	calls map[string]int
}

type grant struct {
	appID, scope string
	person       Person
	expires      time.Time
}

// New makes a fake that knows the apps, by AppID.
func New(apps map[string]App) *Fake {
	return &Fake{apps: apps, codes: map[string]grant{}, tokens: map[string]grant{}, calls: map[string]int{}}
}

// FailNext has the next API calls answer with the errcodes, one each.
func (f *Fake) FailNext(errcodes ...int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.fail = append(f.fail, errcodes...)
}

// Calls is how often the API path was called.
func (f *Fake) Calls(path string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls[path]
}

// Authorize is what the person agreeing at the authorization URL answers:
// the query of the redirect back to its redirect_uri, with a code and the
// state. It fails on a URL that WeChat would refuse.
func (f *Fake) Authorize(authorization string, p Person) (url.Values, string, error) {
	u, err := url.Parse(authorization)
	if err != nil {
		return nil, "", err
	}
	q := u.Query()
	if err := f.check(u.Path, q, u.Fragment); err != nil {
		return nil, "", err
	}
	code := rand.Text()
	f.mu.Lock()
	defer f.mu.Unlock()
	f.codes[code] = grant{appID: q.Get("appid"), scope: q.Get("scope"), person: p, expires: time.Now().Add(5 * time.Minute)}
	return url.Values{"code": {code}, "state": {q.Get("state")}}, q.Get("redirect_uri"), nil
}

type refusal string

func (r refusal) Error() string { return string(r) }

// check refuses an authorization request WeChat would.
func (f *Fake) check(path string, q url.Values, fragment string) error {
	f.mu.Lock()
	_, known := f.apps[q.Get("appid")]
	f.mu.Unlock()
	scopes := map[string][]string{"/connect/qrconnect": {"snsapi_login"}, "/connect/oauth2/authorize": {"snsapi_userinfo", "snsapi_base"}}
	redirect, err := url.Parse(q.Get("redirect_uri"))
	switch {
	case !known:
		return refusal("unknown appid")
	case !slices.Contains(scopes[path], q.Get("scope")):
		return refusal("scope " + q.Get("scope") + " is not one of " + path)
	case q.Get("response_type") != "code":
		return refusal("response_type must be code")
	case err != nil || redirect.Scheme == "" || redirect.Host == "":
		return refusal("redirect_uri is not a URL")
	case fragment != "wechat_redirect":
		return refusal("the URL must end in #wechat_redirect")
	}
	return nil
}

// Handler serves the fake: the authorization pages, a page that answers them
// with a person, and the API.
func (f *Fake) Handler() http.Handler {
	mux := http.NewServeMux()
	for _, path := range []string{"/connect/qrconnect", "/connect/oauth2/authorize"} {
		mux.HandleFunc("GET "+path, f.page)
	}
	mux.HandleFunc("POST /fake/consent", f.consent)
	mux.HandleFunc("GET /sns/oauth2/access_token", f.accessToken)
	mux.HandleFunc("GET /sns/userinfo", f.userInfo)
	return mux
}

var consentPage = template.Must(template.New("").Parse(`<!doctype html>
<meta charset="utf-8"><title>WeChat (fake)</title>
<h1>WeChat (fake)</h1>
<p>Sign in to {{.AppID}} with {{.Scope}}. This is not WeChat.</p>
<form method="post" action="/fake/consent">
  <input type="hidden" name="authorization" value="{{.URL}}">
  <label>User <input name="user" value="ada" required></label>
  <label>Nickname <input name="nickname" value="Ada"></label>
  <label>Picture <input name="picture" type="url"></label>
  <label><input type="checkbox" name="no_unionid" value="1"> Hide the unionid</label>
  <button>Agree</button>
</form>
<form method="get" action="{{.Redirect}}">
  <input type="hidden" name="state" value="{{.State}}">
  <button>Cancel</button>
</form>`))

// page is where the browser signs in. A browser does not send the fragment,
// so the page does not ask for it.
func (f *Fake) page(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	if err := f.check(r.URL.Path, q, "wechat_redirect"); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_ = consentPage.Execute(w, map[string]string{
		"AppID": q.Get("appid"), "Scope": q.Get("scope"), "URL": r.URL.RequestURI() + "#wechat_redirect",
		"Redirect": q.Get("redirect_uri"), "State": q.Get("state"),
	})
}

// consent takes the page's form and sends the browser back.
func (f *Fake) consent(w http.ResponseWriter, r *http.Request) {
	answer, redirect, err := f.Authorize(r.PostFormValue("authorization"), Person{
		User: r.PostFormValue("user"), Nickname: r.PostFormValue("nickname"), Picture: r.PostFormValue("picture"),
		NoUnionID: r.PostFormValue("no_unionid") != "",
	})
	if err != nil || r.PostFormValue("user") == "" {
		http.Error(w, "not a sign-in to agree to", http.StatusBadRequest)
		return
	}
	// A fake sends the browser wherever the sign-in asked, as WeChat does to
	// a redirect_uri of the app's domain.
	http.Redirect(w, r, redirect+"?"+answer.Encode(), http.StatusFound) //nolint:gosec // The redirect_uri of the sign-in.
}

// answer writes WeChat's JSON, which it says is text.
func answer(w http.ResponseWriter, body any) {
	w.Header().Set("Content-Type", "text/plain")
	_ = json.NewEncoder(w).Encode(body) //nolint:errchkjson // Plain values.
}

func failure(w http.ResponseWriter, code int, message string) {
	answer(w, map[string]any{"errcode": code, "errmsg": message})
}

// failed answers a call that FailNext asked to fail, and counts the call.
func (f *Fake) failed(w http.ResponseWriter, r *http.Request) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls[r.URL.Path]++
	if len(f.fail) == 0 {
		return false
	}
	code := f.fail[0]
	f.fail = f.fail[1:]
	failure(w, code, "failed as asked")
	return true
}

func (f *Fake) accessToken(w http.ResponseWriter, r *http.Request) {
	if f.failed(w, r) {
		return
	}
	q := r.URL.Query()
	f.mu.Lock()
	defer f.mu.Unlock()
	a, known := f.apps[q.Get("appid")]
	g, ok := f.codes[q.Get("code")]
	delete(f.codes, q.Get("code"))
	switch {
	case !known:
		failure(w, 40013, "invalid appid")
	case q.Get("secret") != a.Secret:
		failure(w, 40125, "invalid appsecret")
	case q.Get("grant_type") != "authorization_code":
		failure(w, 40002, "invalid grant_type")
	case !ok || g.appID != q.Get("appid") || time.Now().After(g.expires):
		failure(w, 40029, "invalid code")
	default:
		token := rand.Text()
		f.tokens[token] = g
		body := map[string]any{
			"access_token": token, "expires_in": 7200, "refresh_token": rand.Text(),
			"openid": OpenID(g.appID, g.person.User), "scope": g.scope,
		}
		if union := f.unionID(g); union != "" && g.scope != "snsapi_base" {
			body["unionid"] = union
		}
		answer(w, body)
	}
}

func (f *Fake) unionID(g grant) string {
	if platform := f.apps[g.appID].Platform; platform != "" && !g.person.NoUnionID {
		return UnionID(platform, g.person.User)
	}
	return ""
}

func (f *Fake) userInfo(w http.ResponseWriter, r *http.Request) {
	if f.failed(w, r) {
		return
	}
	q := r.URL.Query()
	f.mu.Lock()
	defer f.mu.Unlock()
	g, ok := f.tokens[q.Get("access_token")]
	switch {
	case !ok:
		failure(w, 40001, "invalid credential, access_token is invalid or not latest")
	case g.scope == "snsapi_base":
		failure(w, 48001, "api unauthorized")
	case q.Get("openid") != OpenID(g.appID, g.person.User):
		failure(w, 40003, "invalid openid")
	default:
		body := map[string]any{
			"openid": OpenID(g.appID, g.person.User), "nickname": g.person.Nickname, "sex": 0,
			"province": "", "city": "", "country": "", "headimgurl": g.person.Picture, "privilege": []string{},
		}
		if union := f.unionID(g); union != "" {
			body["unionid"] = union
		}
		answer(w, body)
	}
}
