// Package wechat signs users in with WeChat, which speaks OAuth 2.0 of its
// own rather than OpenID Connect: a website app's QR code (snsapi_login) and
// an Official Account's web authorization inside WeChat (snsapi_userinfo or
// snsapi_base).
package wechat

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/luminyra/ward/internal/application/federation"
	"github.com/luminyra/ward/internal/domain/app"
	"github.com/luminyra/ward/internal/domain/identity"
)

// The hosts of WeChat's endpoints: open.weixin.qq.com, where browsers sign
// in, and api.weixin.qq.com, where ward trades their codes.
const (
	OpenURL = "https://open.weixin.qq.com"
	APIURL  = "https://api.weixin.qq.com"
)

const (
	// maxBody bounds what ward reads of WeChat's answer.
	maxBody = 1 << 16
	// DefaultTimeout is how long a call to WeChat may take when Config says
	// nothing.
	DefaultTimeout = 5 * time.Second
)

// id is what an openid or unionid looks like: WeChat's are 28 characters of
// letters, digits, - and _.
var id = regexp.MustCompile(`^[A-Za-z0-9_-]{1,128}$`)

// Config says where WeChat is.
type Config struct {
	// OpenURL and APIURL replace WeChat's, as for a fake of it; empty are
	// WeChat's own.
	OpenURL, APIURL string
	// Timeout bounds each call; zero is DefaultTimeout.
	Timeout time.Duration
}

// Client implements federation.Upstream for providers of the WeChat kind.
type Client struct {
	http         *http.Client
	openURL, api string
}

// New makes a client of WeChat.
func New(c Config) *Client {
	return &Client{
		// WeChat answers at once or not at all, and a redirect would take the
		// app's secret somewhere else.
		http: &http.Client{Timeout: cmp.Or(c.Timeout, DefaultTimeout), CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		}},
		openURL: strings.TrimSuffix(cmp.Or(c.OpenURL, OpenURL), "/"),
		api:     strings.TrimSuffix(cmp.Or(c.APIURL, APIURL), "/"),
	}
}

// URL is where the browser signs in at WeChat: the website app's QR code, or
// the Official Account's authorization inside WeChat. WeChat has no PKCE or
// nonce: the state, which only the browser that started holds in a cookie,
// is what ties its answer to the sign-in.
func (c *Client) URL(_ context.Context, p app.Provider, r federation.Request) (string, error) {
	w, ok := p.WeChatApp(r.Variant)
	if !ok {
		return "", app.ErrUnknownProvider
	}
	path, scope := "/connect/qrconnect", "snsapi_login"
	if r.Variant == app.WeChatMP {
		path, scope = "/connect/oauth2/authorize", cmp.Or(p.WeChat.MPScope, app.SNSAPIUserInfo)
	}
	// WeChat wants the parameters in this order, and the fragment.
	return c.openURL + path + "?appid=" + url.QueryEscape(w.AppID) + "&redirect_uri=" + url.QueryEscape(r.RedirectURI) +
		"&response_type=code&scope=" + scope + "&state=" + url.QueryEscape(r.State) + "#wechat_redirect", nil
}

// failure is WeChat's answer to a call that failed.
type failure struct {
	Code    int    `json:"errcode"`
	Message string `json:"errmsg"`
}

// err is the failure as federation's error: WeChat being busy or over its
// limits is ErrUnavailable, anything else, such as a used code or a wrong
// secret, ErrRefused.
func (f failure) err(endpoint string) error {
	kind := federation.ErrRefused
	switch f.Code {
	case -1, 45009, 45011:
		kind = federation.ErrUnavailable
	}
	return fmt.Errorf("%w: WeChat's %s answered errcode %d %q", kind, endpoint, f.Code, f.Message)
}

type token struct {
	failure
	AccessToken string `json:"access_token"`
	OpenID      string `json:"openid"`
	UnionID     string `json:"unionid"`
	Scope       string `json:"scope"`
}

type userInfo struct {
	failure
	OpenID   string `json:"openid"`
	UnionID  string `json:"unionid"`
	Nickname string `json:"nickname"`
	Picture  string `json:"headimgurl"`
}

// Exchange trades the code for the user's openid, then, with a scope that
// allows it, asks WeChat for their nickname, picture and unionid.
func (c *Client) Exchange(ctx context.Context, p app.Provider, r federation.Request, a federation.Answer) (identity.External, error) {
	w, ok := p.WeChatApp(r.Variant)
	if !ok {
		return identity.External{}, fmt.Errorf("%w: the provider no longer has the WeChat app of the sign-in", federation.ErrRefused)
	}
	var t token
	if err := c.get(ctx, "/sns/oauth2/access_token", url.Values{
		"appid": {w.AppID}, "secret": {w.Secret}, "code": {a.Code}, "grant_type": {"authorization_code"},
	}, &t); err != nil {
		return identity.External{}, err
	}
	if t.Code != 0 {
		return identity.External{}, t.err("token endpoint")
	}
	if !id.MatchString(t.OpenID) || t.AccessToken == "" || t.UnionID != "" && !id.MatchString(t.UnionID) {
		return identity.External{}, fmt.Errorf("%w: WeChat's token endpoint answered no openid or access token", federation.ErrRefused)
	}
	who := identity.WeChat{AppID: w.AppID, OpenID: t.OpenID, UnionID: t.UnionID}
	var name, picture string
	if r.Variant == app.WeChatOpen || p.WeChat.MPScope != app.SNSAPIBase {
		var u userInfo
		if err := c.get(ctx, "/sns/userinfo", url.Values{"access_token": {t.AccessToken}, "openid": {t.OpenID}, "lang": {"zh_CN"}}, &u); err != nil {
			return identity.External{}, err
		}
		switch {
		case u.Code != 0:
			return identity.External{}, u.err("userinfo endpoint")
		case u.OpenID != t.OpenID:
			return identity.External{}, fmt.Errorf("%w: WeChat's userinfo is of another openid", federation.ErrRefused)
		case u.UnionID != "" && !id.MatchString(u.UnionID),
			u.UnionID != "" && who.UnionID != "" && u.UnionID != who.UnionID:
			return identity.External{}, fmt.Errorf("%w: WeChat's userinfo gives another unionid", federation.ErrRefused)
		}
		who.UnionID = cmp.Or(who.UnionID, u.UnionID)
		name, picture = strings.TrimSpace(u.Nickname), u.Picture
	}
	// Without a unionid the two apps would know the person as two.
	if who.UnionID == "" && p.WeChat.Open.Configured() && p.WeChat.MP.Configured() {
		return identity.External{}, fmt.Errorf("%w: WeChat gave no unionid: bind the website app and the Official Account "+
			"to one WeChat Open Platform account, and use snsapi_userinfo", federation.ErrRefused)
	}
	external := identity.NewWeChat(p.ID, p.Issuer, who, name)
	external.Picture = picture
	return external, nil
}

// get calls an endpoint of WeChat's API and decodes its JSON answer into out.
// What it reports of a failure leaves out the URL, which holds the secret.
func (c *Client) get(ctx context.Context, path string, query url.Values, out any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.api+path+"?"+query.Encode(), nil)
	if err != nil {
		return fmt.Errorf("%w: %s", federation.ErrUnavailable, path)
	}
	req.Header.Set("Accept", "application/json")
	resp, err := c.http.Do(req)
	if err != nil {
		if u, ok := errors.AsType[*url.Error](err); ok {
			err = u.Err
		}
		return fmt.Errorf("%w: WeChat's %s: %w", federation.ErrUnavailable, path, err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxBody))
	switch {
	case err != nil:
		return fmt.Errorf("%w: WeChat's %s: %w", federation.ErrUnavailable, path, err)
	case resp.StatusCode >= http.StatusInternalServerError:
		return fmt.Errorf("%w: WeChat's %s answered %d", federation.ErrUnavailable, path, resp.StatusCode)
	case resp.StatusCode != http.StatusOK:
		return fmt.Errorf("%w: WeChat's %s answered %d", federation.ErrRefused, path, resp.StatusCode)
	}
	// WeChat says text/plain of its JSON.
	if err := json.Unmarshal(body, out); err != nil {
		return fmt.Errorf("%w: WeChat's %s answered no JSON: %w", federation.ErrUnavailable, path, err)
	}
	return nil
}
