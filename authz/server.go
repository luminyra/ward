package authz

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strings"

	"github.com/luminyra/seal"
	"github.com/luminyra/seal/workload"
)

// Authenticate must check the signed token and the current Ward session.
// It fails with ErrDenied for a
// token or session that is not good, which the API answers with 401, and
// with ErrRateLimited for a caller over its budget, answered with 429; any
// other error is answered with 503 and logged.
//
// The handler checks the Actor against the user or machine as they are now.
type Authenticate func(context.Context, string) (Actor, error)

type handler struct {
	db           *sql.DB
	authenticate Authenticate
	logger       *slog.Logger
	callers      []string
}

// NewHandler serves the API from Ward's database. It logs the failures it
// answers with 503 to logger, or to slog.Default when nil. With callers, it
// serves only those services, as the caller that
// github.com/luminyra/seal/workload found in the request's context says: 401
// without a caller, 403 for another one.
func NewHandler(db *sql.DB, authenticate Authenticate, logger *slog.Logger, callers ...string) http.Handler {
	if logger == nil {
		logger = slog.Default()
	}
	h := handler{db, authenticate, logger, callers}
	mux := http.NewServeMux()
	mux.HandleFunc("POST "+Prefix+"principals", h.serve)
	return mux
}

func decode(w http.ResponseWriter, r *http.Request, dst any) error {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBody))
	dec.DisallowUnknownFields()
	if dec.Decode(dst) != nil || dec.Decode(new(any)) != io.EOF {
		return ErrInvalid
	}
	return nil
}

func (h handler) serve(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if len(h.callers) > 0 {
		if err := workload.Require(r.Context(), h.callers...); errors.Is(err, seal.ErrForbidden) {
			w.WriteHeader(http.StatusForbidden)
			return
		} else if err != nil {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
	}
	token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !ok || token == "" {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	a, err := h.authenticate(r.Context(), token)
	switch {
	case errors.Is(err, ErrDenied):
		w.WriteHeader(http.StatusUnauthorized)
		return
	case err != nil:
		h.fail(w, r, "authenticate", err)
		return
	}
	result, err := h.answer(w, r, a)
	switch {
	case errors.Is(err, ErrDenied), errors.Is(err, sql.ErrNoRows):
		w.WriteHeader(http.StatusForbidden)
	case errors.Is(err, ErrInvalid):
		w.WriteHeader(http.StatusBadRequest)
	case err != nil:
		h.fail(w, r, "look up", err)
	default:
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(result)
	}
}

// fail answers a request that could not be served: 429 for a caller over
// its budget, else 503, logging the cause, which the response leaves out.
func (h handler) fail(w http.ResponseWriter, r *http.Request, step string, err error) {
	if errors.Is(err, ErrRateLimited) {
		w.WriteHeader(http.StatusTooManyRequests)
		return
	}
	h.logger.ErrorContext(r.Context(), "authz: request failed", "method", r.Method, "path", r.URL.Path, "step", step, "error", err)
	w.WriteHeader(http.StatusServiceUnavailable)
}

// answer returns the caller a and the principals that r asks about.
func (h handler) answer(w http.ResponseWriter, r *http.Request, a Actor) (Principals, error) {
	var self Principal
	var err error
	if a.Kind == KindMachine {
		self, err = h.caller(r.Context(), a)
	} else {
		self, err = h.user(r.Context(), a.App, a.Org, a.User)
	}
	if err != nil {
		return Principals{}, err
	}
	if !self.Active {
		return Principals{}, ErrDenied
	}
	var input PrincipalsRequest
	if err := decode(w, r, &input); err != nil {
		return Principals{}, err
	}
	return h.principals(r.Context(), self, input.Principals)
}
