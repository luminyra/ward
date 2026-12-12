package gateway

import (
	"net"
	"net/http"
	"net/netip"
	"strings"

	"github.com/luminyra/ward/internal/port/rpc"
)

// ClientIP records the HTTP client's address in the X-Ward-Peer header,
// replacing any value the client sent. A request from a trusted proxy is
// attributed to the address the proxy reports in X-Forwarded-For: the
// rightmost one that is not itself a trusted proxy.
func ClientIP(trusted []netip.Prefix) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			r.Header.Del(rpc.PeerHeader)
			if ip := clientIP(r, trusted); ip.IsValid() {
				r.Header.Set(rpc.PeerHeader, ip.String())
			}
			next.ServeHTTP(w, r)
		})
	}
}

func clientIP(r *http.Request, trusted []netip.Prefix) netip.Addr {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return netip.Addr{}
	}
	ip, err := netip.ParseAddr(host)
	if err != nil {
		return netip.Addr{}
	}
	ip = ip.Unmap()
	if !isTrusted(ip, trusted) {
		return ip
	}
	hops := strings.Split(strings.Join(r.Header.Values("X-Forwarded-For"), ","), ",")
	for i := len(hops) - 1; i >= 0; i-- {
		hop, err := netip.ParseAddr(strings.TrimSpace(hops[i]))
		if err != nil {
			return ip // A garbled list: keep the last address known to be real.
		}
		if ip = hop.Unmap(); !isTrusted(ip, trusted) {
			return ip
		}
	}
	return ip
}

func isTrusted(ip netip.Addr, trusted []netip.Prefix) bool {
	for _, p := range trusted {
		if p.Contains(ip) {
			return true
		}
	}
	return false
}
