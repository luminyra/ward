package app

import (
	"net"
	"net/url"
	"strings"

	"github.com/luminyra/veto"
)

// Origin is a normalized web origin, such as https://app.example.com, that
// may call ward from a browser on behalf of an app.
type Origin string

// MaxOrigins bounds the allowed origins of one app.
const MaxOrigins = 20

// ParseOrigin accepts scheme://host[:port] with no path, query, or
// credentials. It requires https, except for loopback hosts during
// development. The result is lowercase without a default port, which is how
// browsers send the Origin header.
func ParseOrigin(s string) (Origin, error) {
	invalid := veto.Fail("INVALID_ORIGIN", "must be an origin such as https://app.example.com")
	u, err := url.Parse(strings.TrimSpace(s))
	if err != nil || u.Opaque != "" || u.User != nil || u.Host == "" ||
		(u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.Fragment != "" || u.ForceQuery {
		return "", invalid
	}
	scheme, host, port := strings.ToLower(u.Scheme), strings.ToLower(u.Hostname()), u.Port()
	// url.Parse takes commas and the like, as in two origins written as one.
	if strings.Trim(host, "abcdefghijklmnopqrstuvwxyz0123456789-._:") != "" {
		return "", invalid
	}
	switch {
	case scheme == "https":
	case scheme == "http" && isLoopback(host):
	default:
		return "", invalid
	}
	if (scheme == "https" && port == "443") || (scheme == "http" && port == "80") {
		port = ""
	}
	if port != "" {
		host = net.JoinHostPort(host, port)
	} else if strings.Contains(host, ":") {
		host = "[" + host + "]"
	}
	return Origin(scheme + "://" + host), nil
}

func isLoopback(host string) bool {
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}
