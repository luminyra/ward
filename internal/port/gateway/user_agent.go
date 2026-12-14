package gateway

import (
	"net/http"
	"strings"

	"github.com/luminyra/ward/internal/port/rpc"
)

// UserAgent passes each request's User-Agent on to the RPC, which the
// gateway does not do by itself, replacing whatever the client put in the
// header that carries it. A backend's report of its user's is reduced to
// printable ASCII the same way, as metadata must be.
func UserAgent(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		forward(r.Header, rpc.UserAgentHeader, r.UserAgent())
		forward(r.Header, rpc.ClientUserAgentHeader, r.Header.Get(rpc.ClientUserAgentHeader))
		next.ServeHTTP(w, r)
	})
}

// forward sets the header to the printable ASCII of value, or removes it.
func forward(h http.Header, name, value string) {
	value = strings.Map(func(r rune) rune {
		if r < ' ' || r > '~' {
			return -1
		}
		return r
	}, value)
	if value == "" {
		h.Del(name)
		return
	}
	h.Set(name, value)
}
