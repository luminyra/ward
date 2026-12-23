package oidc

import (
	"html"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"github.com/luminyra/ward/internal/domain/session"
	"github.com/luminyra/ward/internal/domain/user"
)

// ask is the authorization request the tests open the login page with.
func (f *fixture) ask(extra url.Values) url.Values {
	q := url.Values{
		"client_id": {f.a.ID().String()}, "redirect_uri": {redirect}, "response_type": {"code"}, "state": {"a state"}, "nonce": {"a nonce"},
		"code_challenge_method": {"S256"}, "code_challenge": {"E9Melhoa2OwvFrEMTJguCHaoeK1t8URWbuGJSstw-cM"},
	}
	maps.Copy(q, extra)
	return q
}

func do(p *Provider, r *http.Request) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	mux := http.NewServeMux()
	for pattern, handler := range p.Handlers() {
		mux.Handle(pattern, handler)
	}
	mux.ServeHTTP(w, r)
	return w
}

// field finds the value of an input, or where a form goes, in a page.
func field(t *testing.T, body, before string) string {
	t.Helper()
	m := regexp.MustCompile(before + `="([^"]*)"`).FindStringSubmatch(body)
	if m == nil {
		t.Fatalf("no %s in the page:\n%s", before, body)
	}
	return html.UnescapeString(m[1])
}

const pageField = `name="page" value`

// pick posts a pick from the menus of the page in body, as its form does.
func pick(t *testing.T, p *Provider, body string, form url.Values) *httptest.ResponseRecorder {
	t.Helper()
	form.Set("page", field(t, body, pageField))
	r := post(p.issuer+lookPath, form)
	r.Header.Set("Origin", p.origin)
	return do(p, r)
}

func TestLookPrecedence(t *testing.T) {
	for _, tc := range []struct {
		name, accept, locales, theme string
		cookies                      map[string]string
		language, class              string
	}{
		{name: "nothing", language: "en"},
		{name: "the browser", accept: "zh-CN,zh;q=0.9", language: "zh-CN"},
		{name: "a pick before the browser", accept: "zh-CN", cookies: map[string]string{languageCookie: "en", themeCookie: "dark"}, language: "en", class: "dark"},
		{name: "the request before a pick", locales: "fr zh", theme: "light", cookies: map[string]string{languageCookie: "en", themeCookie: "dark"}, language: "zh-CN", class: "light"},
		{name: "a region of a language", locales: "en-GB", accept: "zh-CN", language: "en"},
		{name: "languages ward lacks", locales: "fr de", accept: "zh-CN", language: "zh-CN"},
		{name: "as many languages as are read", locales: strings.Repeat("fr ", 84) + "zh", language: "zh-CN"},
		{name: "more languages than are read", locales: strings.Repeat("fr ", 85) + "zh", accept: "en", language: "en"},
		{name: "values that are none", locales: `"><script>`, theme: `dark" onload="x`, cookies: map[string]string{languageCookie: "../en", themeCookie: "dark onload"}, accept: "zh-CN", language: "zh-CN"},
		{name: "system", theme: "system", cookies: map[string]string{themeCookie: "dark"}, language: "en"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p, f := setup(t)
			extra := url.Values{}
			if tc.locales != "" {
				extra.Set(localesParameter, tc.locales)
			}
			if tc.theme != "" {
				extra.Set(themeParameter, tc.theme)
			}
			r := httptest.NewRequestWithContext(t.Context(), "GET", p.issuer+loginPath+"?"+f.ask(extra).Encode(), nil)
			r.Header.Set("Accept-Language", tc.accept)
			for name, value := range tc.cookies {
				r.AddCookie(p.named(name, value, 1))
			}
			w := do(p, r)
			opening := `<html lang="` + tc.language + `"`
			if tc.class != "" {
				opening += ` class="` + tc.class + `"`
			}
			if w.Code != 200 || !strings.Contains(w.Body.String(), opening+">") || w.Header().Get("Content-Language") != tc.language {
				t.Fatalf("status %d, want %s>, got %.200s", w.Code, opening, w.Body)
			}
		})
	}
}

// With a LookDomain the login page opens in what a console shares, and a pick
// there is shared too, by a cookie that scripts read. Without one the shared
// cookies are nothing to ward.
func TestLookShared(t *testing.T) {
	for _, tc := range []struct {
		name, domain, cookies, locales, theme string
		opening                               string
	}{
		{"shared", "example.com", "luminyra_language=zh-CN; luminyra_theme=dark", "", "", `<html lang="zh-CN" class="dark">`},
		{"before ward's own", "example.com", "__Host-ward_language=en; __Host-ward_theme=light; luminyra_language=zh-CN; luminyra_theme=dark", "", "", `<html lang="zh-CN" class="dark">`},
		{"ward's own while nothing is", "example.com", "__Host-ward_language=zh-CN; __Host-ward_theme=dark", "", "", `<html lang="zh-CN" class="dark">`},
		{"after the request", "example.com", "luminyra_language=zh-CN; luminyra_theme=dark", "en", "light", `<html lang="en" class="light">`},
		{"values that are none", "example.com", `luminyra_language="><script>; luminyra_theme=dark" onload="x`, "", "", `<html lang="en">`},
		{"the first that is one", "example.com", "luminyra_theme=sepia; luminyra_theme=dark; luminyra_theme=light; luminyra_language=fr; luminyra_language=zh-CN", "", "", `<html lang="zh-CN" class="dark">`},
		{"more than are read", "example.com", strings.Repeat("luminyra_theme=sepia; ", 4) + "luminyra_theme=dark", "", "", `<html lang="en">`},
		{"not shared", "", "luminyra_language=zh-CN; luminyra_theme=dark", "", "", `<html lang="en">`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p, f := setup(t)
			p.LookDomain = tc.domain
			extra := url.Values{}
			if tc.locales != "" {
				extra = url.Values{localesParameter: {tc.locales}, themeParameter: {tc.theme}}
			}
			r := httptest.NewRequestWithContext(t.Context(), "GET", p.issuer+loginPath+"?"+f.ask(extra).Encode(), nil)
			r.Header.Set("Cookie", tc.cookies)
			if w := do(p, r); w.Code != 200 || !strings.Contains(w.Body.String(), tc.opening) {
				t.Fatalf("status %d, want %s, got %.200s", w.Code, tc.opening, w.Body)
			}
		})
	}
}

func TestLookShares(t *testing.T) {
	p, f := setup(t)
	login := do(p, httptest.NewRequestWithContext(t.Context(), "GET", p.issuer+loginPath+"?"+f.ask(nil).Encode(), nil)).Body.String()
	if alone := pick(t, p, login, url.Values{"theme": {"dark"}}).Header().Values("Set-Cookie"); len(alone) != 1 {
		t.Errorf("without a domain: %q", alone)
	}
	p.LookDomain = "example.com"
	for form, want := range map[string]string{
		"theme=dark":     "luminyra_theme=dark; Path=/; Domain=example.com; Max-Age=31536000; Secure; SameSite=Lax",
		"language=zh-CN": "luminyra_language=zh-CN; Path=/; Domain=example.com; Max-Age=31536000; Secure; SameSite=Lax",
	} {
		values, err := url.ParseQuery(form)
		if err != nil {
			t.Fatal(err)
		}
		// What was shared before does not hold back the pick.
		values.Set("page", field(t, login, pageField))
		r := post(p.issuer+lookPath, values)
		r.Header.Set("Origin", p.origin)
		r.Header.Set("Cookie", "luminyra_theme=light; luminyra_language=en")
		w := do(p, r)
		if got := w.Header().Values("Set-Cookie"); len(got) != 2 || got[1] != want || !strings.HasPrefix(got[0], "__Host-ward_") {
			t.Errorf("%s set %q, want %s", form, got, want)
		}
		if body := w.Body.String(); !strings.Contains(body, `class="dark"`) && !strings.Contains(body, `lang="zh-CN"`) {
			t.Errorf("%s shows %.120s", form, body)
		}
	}
}

// A pick leaves the page as it stood: the request, what went wrong and the
// name typed. It is remembered in cookies no script reads.
func TestLookKeepsThePage(t *testing.T) {
	p, f := setup(t)
	f.signInError = session.ErrInvalidCredentials
	target := p.issuer + loginPath + "?" + f.ask(url.Values{localesParameter: {"en"}, themeParameter: {""}}).Encode()
	r := post(target, url.Values{"action": {"password"}, "identifier": {"ada@example.com"}, "password": {"no"}})
	r.Header.Set("Origin", p.origin)
	failed := do(p, r)
	if failed.Code != 401 || !strings.Contains(failed.Body.String(), "Wrong") && !strings.Contains(failed.Body.String(), "ncorrect") {
		t.Fatalf("status %d: %s", failed.Code, failed.Body)
	}

	w := pick(t, p, failed.Body.String(), url.Values{"language": {"zh-CN"}, "identifier": {"grace@example.com"}, "password": {"typed"}})
	body := w.Body.String()
	if w.Code != 200 || w.Header().Get("Location") != "" || !strings.Contains(body, `<html lang="zh-CN">`) || !strings.Contains(body, "账号或密码错误") {
		t.Fatalf("status %d: %s", w.Code, body)
	}
	if got := field(t, body, `name="identifier" value`); got != "grace@example.com" {
		t.Errorf("the name typed became %q", got)
	}
	if strings.Contains(body, "typed") {
		t.Error("the password came back in the page")
	}
	action, err := url.Parse(field(t, body, `<form method="post" action`))
	if err != nil {
		t.Fatal(err)
	}
	want := f.ask(url.Values{localesParameter: {"zh-CN"}, themeParameter: {""}})
	if got := action.Query(); action.Scheme+"://"+action.Host+action.Path != p.issuer+loginPath || got.Encode() != want.Encode() {
		t.Errorf("the form goes to %s, want the request %s", action, want.Encode())
	}
	cookie := w.Header().Get("Set-Cookie")
	for _, part := range []string{"__Host-ward_language=zh-CN;", "Path=/", "Max-Age=31536000", "HttpOnly", "Secure", "SameSite=Lax"} {
		if !strings.Contains(cookie, part) {
			t.Errorf("cookie %q lacks %s", cookie, part)
		}
	}

	dark := pick(t, p, body, url.Values{"theme": {"dark"}})
	if got := dark.Body.String(); !strings.Contains(got, `<html lang="zh-CN" class="dark">`) || !strings.Contains(dark.Header().Get("Set-Cookie"), "__Host-ward_theme=dark;") {
		t.Errorf("%q, %.120s", dark.Header().Get("Set-Cookie"), got)
	}
}

func TestLookRefuses(t *testing.T) {
	p, f := setup(t)
	login := do(p, httptest.NewRequestWithContext(t.Context(), "GET", p.issuer+loginPath+"?"+f.ask(nil).Encode(), nil)).Body.String()
	good := field(t, login, pageField)
	for _, tc := range []struct {
		name, origin string
		form         url.Values
		status       int
	}{
		{"another site", "https://evil.test", url.Values{"theme": {"dark"}, "page": {good}}, 403},
		{"another language", p.origin, url.Values{"language": {"fr"}, "page": {good}}, 400},
		{"another scheme", p.origin, url.Values{"theme": {"sepia"}, "page": {good}}, 400},
		{"no pick", p.origin, url.Values{"page": {good}}, 400},
		{"no page", p.origin, url.Values{"theme": {"dark"}}, 400},
		{"a page that leads away", p.origin, url.Values{"theme": {"dark"}, "page": {`{"Step":"message","BackURL":"https://evil.test/oauth2/login"}`}}, 400},
		{"a page that leads to a host like ward's", p.origin, url.Values{"theme": {"dark"}, "page": {`{"Step":"message","ContinueURL":"` + p.issuer + `.evil.test/oauth2/x"}`}}, 400},
		{"a page that scripts", p.origin, url.Values{"theme": {"dark"}, "page": {`{"Step":"message","ContinueURL":"javascript:alert(1)"}`}}, 400},
		{"a page that posts away", p.origin, url.Values{"theme": {"dark"}, "page": {`{"Step":"identify","Password":true,"Action":"//evil.test/oauth2/login"}`}}, 400},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := post(p.issuer+lookPath, tc.form)
			r.Header.Set("Origin", tc.origin)
			w := do(p, r)
			if w.Code != tc.status || w.Header().Get("Location") != "" || strings.Contains(w.Body.String(), "evil.test") {
				t.Fatalf("status %d, want %d: %s", w.Code, tc.status, w.Body)
			}
		})
	}
}

// The menus are on every page, in the page's own form so that they work
// without a script, and the policy admits nothing for them.
func TestLookOnEveryPage(t *testing.T) {
	p, f := setup(t)
	if err := f.a.SetSignUp([]user.Kind{"email"}); err != nil {
		t.Fatal(err)
	}
	link := "?client_id=" + f.a.ID().String() + "&token=t"
	for name, target := range map[string]string{
		"sign in": loginPath + "?" + f.ask(nil).Encode(), "sign up": signUpPath + "?" + f.ask(nil).Encode(), "forgot": forgotPath + "?" + f.ask(nil).Encode(),
		"reset": resetPath + link, "verify": verifyPath + link, "confirm": confirmPath + link, "sign out": logoutPath + "?client_id=" + f.a.ID().String(), "refused": loginPath,
	} {
		t.Run(name, func(t *testing.T) {
			w := do(p, httptest.NewRequestWithContext(t.Context(), "GET", p.issuer+target, nil))
			body := w.Body.String()
			if strings.Count(body, `id="main"`) != 1 || strings.Count(body, `formaction="`+p.issuer+lookPath+`" formnovalidate name="language"`) != 2 || strings.Count(body, `formnovalidate name="theme"`) != 3 {
				t.Fatalf("no menus: %s", body)
			}
			nonce := field(t, body, `<style nonce`)
			want := "default-src 'none'; img-src 'self' https://images.luminyra.dev; style-src 'nonce-" + nonce + "'; script-src 'nonce-" + nonce + "'; connect-src 'self'; base-uri 'none'; frame-ancestors 'none'"
			if got := w.Header().Get("Content-Security-Policy"); got != want {
				t.Errorf("policy %q", got)
			}
			if again := pick(t, p, body, url.Values{"language": {"zh-CN"}}); again.Code != 200 || !strings.Contains(again.Body.String(), `<html lang="zh-CN">`) {
				t.Errorf("a pick answered %d: %s", again.Code, again.Body)
			}
		})
	}
}

// An app hears what was picked only when it asked with a ui_theme.
func TestAnswerLook(t *testing.T) {
	for _, tc := range []struct {
		name            string
		extra           url.Values
		cookies         bool
		language, theme string
	}{
		{"an app that asks", url.Values{themeParameter: {""}}, true, "zh-CN", "dark"},
		{"one that does not", nil, true, "", ""},
		{"nothing picked", url.Values{themeParameter: {""}}, false, "", ""},
		{"what it sent itself", url.Values{localesParameter: {"en"}, themeParameter: {"light"}}, true, "en", "light"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p, f := setup(t)
			r := httptest.NewRequestWithContext(t.Context(), "GET", p.issuer+authorizePath+"?"+f.ask(tc.extra).Encode(), nil)
			r.Header.Set("Accept-Language", "zh-CN")
			if tc.cookies {
				r.AddCookie(p.named(languageCookie, "zh-CN", 1))
				r.AddCookie(p.named(themeCookie, "dark", 1))
			}
			w := do(p, r)
			to, err := url.Parse(w.Header().Get("Location"))
			if err != nil || w.Code != 303 {
				t.Fatalf("status %d, %v", w.Code, err)
			}
			q := to.Query()
			if q.Get("code") != "grant" || q.Get("state") != "a state" || q.Get(localesParameter) != tc.language || q.Get(themeParameter) != tc.theme {
				t.Errorf("answered %s", to)
			}
		})
	}
}

func TestLookCookieOnPlainHTTP(t *testing.T) {
	p, _ := setup(t)
	p.issuer, p.origin = "http://localhost:8080", "http://localhost:8080"
	c := p.named(themeCookie, "dark", lookAge)
	if c.Name != themeCookie || c.Secure || !c.HttpOnly || c.SameSite != http.SameSiteLaxMode {
		t.Errorf("%+v", c)
	}
}
