package gateway

import (
	"net/http"
	"net/http/httptest"
	"net/netip"
	"testing"

	"github.com/luminyra/ward/internal/port/rpc"
)

func TestClientIP(t *testing.T) {
	trusted := []netip.Prefix{netip.MustParsePrefix("10.0.0.0/8")}
	for name, tc := range map[string]struct {
		remote, forwarded, want string
	}{
		"direct client":           {"203.0.113.7:5000", "", "203.0.113.7"},
		"direct client forging":   {"203.0.113.7:5000", "198.51.100.1", "203.0.113.7"},
		"through a trusted proxy": {"10.0.0.2:5000", "198.51.100.1", "198.51.100.1"},
		"through two proxies":     {"10.0.0.2:5000", "192.0.2.9, 198.51.100.1, 10.0.0.3", "198.51.100.1"},
		"proxy without a header":  {"10.0.0.2:5000", "", "10.0.0.2"},
		"garbled header":          {"10.0.0.2:5000", "nope", "10.0.0.2"},
		"only proxies":            {"10.0.0.2:5000", "10.0.0.3", "10.0.0.3"},
		"mapped IPv4":             {"[::ffff:203.0.113.7]:5000", "", "203.0.113.7"},
		"unparsable remote":       {"pipe", "", ""},
		"remote without an IP":    {"host:80", "", ""},
	} {
		r := httptest.NewRequest(http.MethodGet, "/", nil)
		r.RemoteAddr = tc.remote
		r.Header.Set(rpc.PeerHeader, "192.0.2.1") // A client's own value never survives.
		if tc.forwarded != "" {
			r.Header.Set("X-Forwarded-For", tc.forwarded)
		}
		var got string
		ClientIP(trusted)(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
			got = r.Header.Get(rpc.PeerHeader)
		})).ServeHTTP(httptest.NewRecorder(), r)
		if got != tc.want {
			t.Errorf("%s: got %q, want %q", name, got, tc.want)
		}
	}
}
