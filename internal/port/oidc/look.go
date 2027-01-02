package oidc

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"slices"
	"strings"

	"github.com/luminyra/glot"
)

// The look of ward's pages is their language and their scheme. For each, the
// first of these that names one ward has decides: the request, by ui_locales
// and ui_theme; what the consoles and ward share in the cookies of
// Config.LookDomain; what was picked on a page of ward's in this browser, which
// a cookie of ward's own keeps; and what the browser asks for.
//
// ui_locales is OpenID Connect's, and ui_theme is ward's own: "light", "dark"
// or "system". An app that sends ui_theme, if only empty, is told both with
// its answer, as far as anything was picked, so that a pick on the login page
// goes on in the app.
const (
	localesParameter = "ui_locales"
	themeParameter   = "ui_theme"
	languageCookie   = "ward_language"
	themeCookie      = "ward_theme"
)

// The cookies of a LookDomain, which @luminyra/console names the same. Scripts
// of the consoles read them, and any host of the domain may set them.
var sharedCookies = map[string]string{languageCookie: "luminyra_language", themeCookie: "luminyra_theme"}

// themes are the schemes to pick from, by the keys of their names.
var themes = []string{"system", "light", "dark"}

// maxLocales bounds the ui_locales that are read, in bytes; more than any
// list of languages takes are none. It is read before the rate limits.
const maxLocales = 256

// maxKept bounds the shared cookies of one name that are read. Any host of the
// domain may set some, and a browser sends them all.
const maxKept = 4

// lookAge is how long a browser remembers a pick, in seconds.
const lookAge = 365 * 24 * 60 * 60

// picked is what someone picked; each is "" while nothing was.
type picked struct{ language, theme string }

type pickedKey struct{}

// withLook returns the request with its look decided, q being the parameters
// of the authorization request it is about. What was picked takes the place
// of the browser's Accept-Language, which the errors and emails that the
// request causes are written by.
func (p *Provider) withLook(r *http.Request, q url.Values) *http.Request {
	var pick picked
	if locales := q.Get(localesParameter); len(locales) <= maxLocales {
		for tag := range strings.FieldsSeq(locales) {
			if pick.language = p.language(tag); pick.language != "" {
				break
			}
		}
	}
	for _, tag := range p.kept(r, languageCookie) {
		if pick.language == "" {
			pick.language = p.language(tag)
		}
	}
	for _, theme := range append([]string{q.Get(themeParameter)}, p.kept(r, themeCookie)...) {
		if pick.theme == "" && slices.Contains(themes, theme) {
			pick.theme = theme
		}
	}
	r = r.WithContext(context.WithValue(r.Context(), pickedKey{}, pick))
	if pick.language != "" {
		r.Header = r.Header.Clone()
		r.Header.Set("Accept-Language", pick.language)
	}
	return r
}

// language returns the language of ward's that tag names, a region's such as
// en-GB too, or "". For falls back to the default, which does not count.
func (p *Provider) language(tag string) string {
	primary, _, _ := strings.Cut(strings.ToLower(tag), "-")
	if language := p.Messages.For(tag).Language(); primary != "" && strings.HasPrefix(language+"-", primary+"-") {
		return language
	}
	return ""
}

// kept is what the cookies say was picked, what is shared first. None of it is
// checked, and a browser may send several of one name; maxKept are read.
func (p *Provider) kept(r *http.Request, name string) []string {
	var values []string
	if p.LookDomain != "" {
		for _, c := range r.CookiesNamed(sharedCookies[name]) {
			if len(values) < maxKept {
				values = append(values, c.Value)
			}
		}
	}
	for _, c := range r.CookiesNamed(p.named(name, "", 0).Name) {
		values = append(values, c.Value)
	}
	return values
}

// remember keeps a pick in this browser, for ward's own pages and, with a
// LookDomain, for the consoles.
func (p *Provider) remember(w http.ResponseWriter, name, value string) {
	own := p.named(name, value, lookAge)
	http.SetCookie(w, own)
	if p.LookDomain == "" {
		return
	}
	//nolint:gosec // Scripts of the consoles read it, and it is as Secure as ward's own.
	http.SetCookie(w, &http.Cookie{Name: sharedCookies[name], Value: value, Domain: p.LookDomain, Path: "/", MaxAge: lookAge, Secure: own.Secure, SameSite: http.SameSiteLaxMode})
}

// answerLook adds what was picked to the answer to an app that asked with a
// ui_theme.
func answerLook(r *http.Request, asked, answer url.Values) {
	if !asked.Has(themeParameter) {
		return
	}
	pick, _ := r.Context().Value(pickedKey{}).(picked)
	if pick.language != "" {
		answer.Set(localesParameter, pick.language)
	}
	if pick.theme != "" {
		answer.Set(themeParameter, pick.theme)
	}
}

// words are a text in each of ward's languages, so that a page can be shown
// again in another one.
type words map[string]string

// say is the text of a key in every language.
func (p *Provider) say(key string, args ...any) words {
	w := words{}
	for _, language := range p.Messages.Languages() {
		w[language] = p.Messages.For(language).T(key, args...)
	}
	return w
}

// In is the text in the language of l.
func (w words) In(l *glot.Localizer) string { return w[l.Language()] }

// lookMenus are the menus of a page, and State the page itself: the view, for
// look to show again. The menus post the page's main form, so that what is
// typed there comes along without a script; Alone reports a page without one.
type lookMenus struct {
	Action, State string
	Alone         bool
	Theme         string
	Languages     []language
	Themes        []string
}

type language struct{ Tag, Name string }

// Languages are named in themselves.
var languageNames = map[string]string{"en": "English", "zh-CN": "中文"}

func (p *Provider) menus(r *http.Request, v view) (lookMenus, error) {
	state, err := json.Marshal(v)
	if err != nil {
		return lookMenus{}, err
	}
	pick, _ := r.Context().Value(pickedKey{}).(picked)
	m := lookMenus{Action: p.issuer + lookPath, State: string(state), Theme: pick.theme, Themes: themes,
		Alone: v.Step == stepMessage || v.Step == stepIdentify && !v.Password && !v.Code}
	if m.Theme == "" {
		m.Theme = themes[0]
	}
	for _, tag := range p.Messages.Languages() {
		name := languageNames[tag]
		if name == "" {
			name = tag
		}
		m.Languages = append(m.Languages, language{tag, name})
	}
	return m, nil
}

// look takes a pick from the menus of a page: it remembers it, and shows the
// page again as it stood, with its error and the name typed. It redirects
// nowhere, and the page it shows leads only to ward's own.
func (p *Provider) look(w http.ResponseWriter, r *http.Request) {
	if !p.posted(w, r) {
		return
	}
	var v view
	if err := json.Unmarshal([]byte(r.PostForm.Get("page")), &v); err != nil {
		p.errorPage(w, r, http.StatusBadRequest, "page/invalid_request")
		return
	}
	pick := url.Values{}
	if tag := r.PostForm.Get("language"); slices.Contains(p.Messages.Languages(), tag) {
		pick.Set(localesParameter, tag)
		p.remember(w, languageCookie, tag)
	} else if theme := r.PostForm.Get("theme"); slices.Contains(themes, theme) {
		pick.Set(themeParameter, theme)
		p.remember(w, themeCookie, theme)
	} else {
		p.errorPage(w, r, http.StatusBadRequest, "page/invalid_request")
		return
	}
	// The request that the page belongs to asks for the pick from now on, if it
	// asked for a look at all.
	var asked url.Values
	for _, address := range []*string{&v.Action, &v.SignUpURL, &v.ForgotURL, &v.BackURL, &v.ContinueURL} {
		if *address == "" {
			continue
		}
		u, err := url.Parse(*address)
		if err != nil || !strings.HasPrefix(*address, p.issuer+"/oauth2/") {
			p.errorPage(w, r, http.StatusBadRequest, "page/invalid_request")
			return
		}
		q := u.Query()
		for name := range pick {
			if q.Has(name) || q.Has(themeParameter) {
				q.Set(name, pick.Get(name))
			}
		}
		u.RawQuery = q.Encode()
		*address = u.String()
		if asked == nil {
			asked = q
		}
	}
	for _, name := range []string{"identifier", "email"} {
		if r.PostForm.Has(name) {
			v.Identifier = strings.TrimSpace(r.PostForm.Get(name))
		}
	}
	if picked := r.PostForm.Get("organization"); r.PostForm.Has("organization") {
		for i := range v.Organizations {
			v.Organizations[i].Picked = v.Organizations[i].ID == picked
		}
	}
	// The other of the two stays as the page had it.
	merged := url.Values{localesParameter: {asked.Get(localesParameter)}, themeParameter: {asked.Get(themeParameter)}}
	for name := range pick {
		merged.Set(name, pick.Get(name))
	}
	p.render(w, p.withLook(r, merged), http.StatusOK, v)
}
