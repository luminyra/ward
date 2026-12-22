package app

import (
	"net/url"
	"strings"

	"github.com/luminyra/veto"
)

// Link is an app page that ward's emails point to, such as
// https://app.example.com/verify-email. Ward adds a token query parameter.
type Link string

// EmailLinks are the pages an app's emails point to. An empty Link means
// the app has not set one, and ward sends no email that needs it.
type EmailLinks struct {
	VerifyEmail   Link
	ResetPassword Link
	ChangeEmail   Link
}

const maxLinkLength = 2000

// ParseLink accepts an absolute https URL, or http on a loopback host
// during development, without credentials or a fragment. Its query may not
// already hold a token. An empty string parses as the empty Link.
func ParseLink(s string) (Link, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return "", nil
	}
	invalid := veto.Fail("INVALID_LINK", "must be a URL such as https://app.example.com/verify-email")
	u, err := url.Parse(s)
	if err != nil || len(s) > maxLinkLength || u.Opaque != "" || u.User != nil || u.Host == "" || u.Fragment != "" {
		return "", invalid
	}
	switch scheme := strings.ToLower(u.Scheme); {
	case scheme == "https":
	case scheme == "http" && veto.Loopback(strings.ToLower(u.Hostname())):
	default:
		return "", invalid
	}
	if q, err := url.ParseQuery(u.RawQuery); err != nil || q.Has("token") {
		return "", invalid
	}
	return Link(u.String()), nil
}

// With returns the link carrying token.
func (l Link) With(token string) string {
	u, _ := url.Parse(string(l)) // ParseLink accepted it.
	q := u.Query()
	q.Set("token", token)
	u.RawQuery = q.Encode()
	return u.String()
}
