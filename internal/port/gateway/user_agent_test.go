package gateway

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/luminyra/ward/internal/port/rpc"
)

// The request's own User-Agent replaces what a client claims for it, and
// only printable ASCII goes on as metadata.
func TestUserAgent(t *testing.T) {
	var got http.Header
	handler := UserAgent(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { got = r.Header }))
	send := func(headers map[string]string) {
		r := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/v1/me", nil)
		for k, v := range headers {
			r.Header.Set(k, v)
		}
		handler.ServeHTTP(httptest.NewRecorder(), r)
	}
	send(map[string]string{"User-Agent": "Mozilla/5.0 é", rpc.UserAgentHeader: "forged", rpc.ClientUserAgentHeader: "téléphone"})
	if got.Get(rpc.UserAgentHeader) != "Mozilla/5.0 " || got.Get(rpc.ClientUserAgentHeader) != "tlphone" {
		t.Fatalf("got %v", got)
	}
	send(map[string]string{"User-Agent": "", rpc.UserAgentHeader: "forged"})
	if _, present := got[http.CanonicalHeaderKey(rpc.UserAgentHeader)]; present {
		t.Fatalf("a forged header survived: %v", got)
	}
}
