// Package gateway holds the policies the HTTP gateway applies before a
// request reaches an RPC.
package gateway

import (
	"context"
	"log/slog"
	"net/http"
	"uuid"

	"github.com/luminyra/trans"
	"github.com/luminyra/ward/internal/port/rpc"
)

// Origins says which browser origins apps allow. With the zero appID it
// asks whether any app allows the origin.
type Origins interface {
	OriginAllowed(ctx context.Context, appID uuid.UUID, origin string) (bool, error)
}

// CORS admits browser requests from the origins an app allows and rejects
// every other request that carries an Origin header. Requests without
// Origin, such as calls from an app's backend, pass through.
//
// A preflight cannot carry X-Ward-App, so it succeeds when any app allows
// the origin; the request that follows is checked against the app it names.
// The only Authorization a browser may send is a signed-in user's access
// token: secret keys and the admin token never belong in a browser.
func CORS(origins Origins, logger *slog.Logger, clients rpc.Limiter) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			origin := r.Header.Get("Origin")
			if origin == "" {
				next.ServeHTTP(w, r)
				return
			}
			w.Header().Add("Vary", "Origin")
			preflight := r.Method == http.MethodOptions && r.Header.Get("Access-Control-Request-Method") != ""
			var appID uuid.UUID
			if !preflight {
				// A browser request must name its app.
				id, err := uuid.Parse(r.Header.Get(rpc.AppHeader))
				if err != nil {
					trans.WriteError(w, r, errOriginNotAllowed)
					return
				}
				appID = id
				if a := r.Header.Get("Authorization"); a != "" && !rpc.IsAccessToken(a) {
					trans.WriteError(w, r, errBrowserCredential)
					return
				}
			}
			ok, err := origins.OriginAllowed(r.Context(), appID, origin)
			if err != nil {
				logger.ErrorContext(r.Context(), "origin check failed", slog.Any("error", err))
				trans.WriteError(w, r, errOriginCheck)
				return
			}
			if !ok {
				if !preflight {
					if err := rpc.CheckOrigin(clients, r.RemoteAddr); err != nil {
						trans.WriteError(w, r, err)
						return
					}
				}
				trans.WriteError(w, r, errOriginNotAllowed)
				return
			}
			h := w.Header()
			h.Set("Access-Control-Allow-Origin", origin)
			h.Set("Access-Control-Allow-Credentials", "true")
			if !preflight {
				next.ServeHTTP(w, r)
				return
			}
			h.Add("Vary", "Access-Control-Request-Method, Access-Control-Request-Headers")
			h.Set("Access-Control-Allow-Methods", "GET, POST, PATCH, DELETE")
			h.Set("Access-Control-Allow-Headers", "Authorization, Content-Type, X-Invite-Code, X-Ward-App, X-Ward-For-App")
			h.Set("Access-Control-Max-Age", "600")
			w.WriteHeader(http.StatusNoContent)
		})
	}
}
