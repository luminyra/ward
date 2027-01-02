// Package console serves ward's operator API as MCP tools at /console/mcp,
// for an AI that works in the name of the operator who signed it in. A tool
// call becomes a request to the HTTP gateway, which checks, limits and records
// it as one of Deck's. See docs/mcp.md of Deck.
package console

import (
	"net/http"

	"github.com/luminyra/dock"
	"github.com/luminyra/dock/httptools"
	"github.com/luminyra/ward/internal/port/rpc"
)

// Path is where the endpoint is, in every service that Deck manages.
const Path = "/console/mcp"

// profile answers whoever is signed in, and refuses anyone else.
const profile = "/v1/me"

const instructions = `ward keeps the accounts of every app: who may sign in, how, and with which roles.
An app is the appId that most operations take; find it with list_apps. Apps with the same poolId share their users, and some settings with them.
Most set_ operations replace all that they name: read the app with get_app first, and send what is to stay as it is, too.`

// New returns the endpoint. gateway is the HTTP gateway as browsers reach it,
// and log writes the access log: each call gets a record of its own there, under
// the path that Deck would have called.
func New(gateway http.Handler, log func(http.Handler) http.Handler, version string) (http.Handler, error) {
	tools, err := Tools()
	if err != nil {
		return nil, err
	}
	logged := log(gateway)
	endpoint, err := httptools.New(httptools.Config{
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			// Asked before every call, whose record says who it was.
			if r.Method == http.MethodGet && r.URL.Path == profile {
				gateway.ServeHTTP(w, r)
				return
			}
			logged.ServeHTTP(w, r)
		}),
		Tools: tools,
		// Any signed-in user may list the tools. ward refuses each call to
		// whoever is no operator.
		Probe: "GET " + profile,
		Prepare: func(out, in *http.Request) {
			// The app that the token must be of, when the caller names one.
			if app := in.Header.Get(rpc.AppHeader); app != "" {
				out.Header.Set(rpc.AppHeader, app)
			}
		},
		Server: dock.Options{Name: "ward", Version: version, Instructions: instructions},
	})
	if err != nil {
		return nil, err
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// A proxy on ward's own machine may pass its name on, which dock would
		// refuse on loopback. That guards servers without authentication
		// against rebound names; every request here has a token.
		r = r.WithContext(r.Context())
		r.Host = "localhost"
		endpoint.ServeHTTP(w, r)
	}), nil
}
