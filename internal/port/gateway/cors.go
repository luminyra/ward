// Package gateway holds the policies the HTTP gateway applies before a
// request reaches an RPC.
package gateway

import (
	"log/slog"
	"net/http"
	"uuid"

	"github.com/luminyra/ward/internal/application/app/query"
	"github.com/luminyra/ward/internal/port/rpc"
	"github.com/luminyra/ward/pkg/usecase"
)

// CORS admits browser requests from the origins an app allows and rejects
// every other request that carries an Origin header. Requests without
// Origin, such as calls from an app's backend, pass through.
//
// A preflight cannot carry X-Ward-App, so it succeeds when any app allows
// the origin; the request that follows is checked against the app it names.
// Browsers may not send Authorization: secret keys and the admin token never
// belong in a browser.
func CORS(checkOrigin usecase.Query[query.CheckOriginQuery, bool], logger *slog.Logger) func(http.Handler) http.Handler {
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
					http.Error(w, "origin not allowed", http.StatusForbidden)
					return
				}
				appID = id
			}
			ok, err := checkOrigin.Handle(r.Context(), query.CheckOriginQuery{AppID: appID, Origin: origin})
			if err != nil {
				logger.ErrorContext(r.Context(), "origin check failed", slog.Any("error", err))
				http.Error(w, "origin check failed", http.StatusServiceUnavailable)
				return
			}
			if !ok {
				http.Error(w, "origin not allowed", http.StatusForbidden)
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
			h.Set("Access-Control-Allow-Methods", "GET, POST")
			h.Set("Access-Control-Allow-Headers", "Content-Type, X-Ward-App")
			h.Set("Access-Control-Max-Age", "600")
			w.WriteHeader(http.StatusNoContent)
		})
	}
}
