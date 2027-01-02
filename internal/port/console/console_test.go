package console

import (
	"context"
	"maps"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/luminyra/dock/httptools/httptoolstest"
	"github.com/luminyra/ward/internal/port/rpc"
)

// Every method of ward is a tool, or has a reason not to be.
func TestEveryMethodHasATool(t *testing.T) {
	tools, err := Tools()
	if err != nil {
		t.Fatal(err)
	}
	var routes []string
	excluded := map[string]string{}
	for _, s := range Services() {
		routes = append(routes, s.Routes()...)
		maps.Copy(excluded, s.Excluded())
	}
	httptoolstest.Complete(t, routes, tools, excluded)

	names := map[string]bool{}
	for _, tool := range tools {
		if names[tool.Name] {
			t.Errorf("two tools are called %s", tool.Name)
		}
		names[tool.Name] = true
		if !slices.ContainsFunc([]string{"/v1/apps", "/v1/me"}, func(p string) bool {
			_, path, _ := strings.Cut(tool.Route, " ")
			return strings.HasPrefix(path, p)
		}) {
			required, _ := tool.Input["required"].([]string)
			if !slices.Contains(required, appID) || tool.Params[appID].Name != rpc.ForAppHeader {
				t.Errorf("%s does not say which app it acts for", tool.Name)
			}
		}
	}
}

// fakeGateway knows one token and notes what it is asked.
type fakeGateway struct{ got []*http.Request }

func (g *fakeGateway) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	g.got = append(g.got, r)
	if r.Header.Get("Authorization") != "Bearer good" {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write([]byte(`{}`))
}

func TestCallsReachTheGateway(t *testing.T) {
	gateway := &fakeGateway{}
	var logged []string
	log := func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			logged = append(logged, r.Method+" "+r.URL.Path+" "+r.UserAgent())
			next.ServeHTTP(w, r)
		})
	}
	h, err := New(gateway, log, "v1")
	if err != nil {
		t.Fatal(err)
	}
	call := func(token string) int {
		// As from a proxy on the same machine, which passes its own name on.
		ctx := context.WithValue(t.Context(), http.LocalAddrContextKey, &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 8080})
		r := httptest.NewRequestWithContext(ctx, http.MethodPost, Path, strings.NewReader(
			`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"disable_machine","arguments":{"appId":"shop","machineId":"machine_1"}}}`))
		for k, v := range map[string]string{"Authorization": "Bearer " + token, "Content-Type": "application/json", "Accept": "application/json, text/event-stream", "User-Agent": "claude-code/2.1", rpc.AppHeader: "deck"} {
			r.Header.Set(k, v)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w.Code
	}
	if code := call("bad"); code != http.StatusUnauthorized || len(gateway.got) != 1 {
		t.Fatalf("a bad token: %d after %d requests", code, len(gateway.got))
	}
	if code := call("good"); code != http.StatusOK || len(gateway.got) != 3 {
		t.Fatalf("a good one: %d after %d requests", code, len(gateway.got))
	}
	last := gateway.got[2]
	if last.Method+" "+last.URL.Path != "POST /v1/machines/machine_1:disable" || last.Header.Get(rpc.ForAppHeader) != "shop" || last.Header.Get(rpc.AppHeader) != "deck" {
		t.Errorf("asked for %s %s with %v", last.Method, last.URL.Path, last.Header)
	}
	// The question who it is goes without a record of its own.
	if want := []string{"POST /v1/machines/machine_1:disable mcp claude-code/2.1"}; !slices.Equal(logged, want) {
		t.Errorf("logged %q, want %q", logged, want)
	}
}
