package authz

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"uuid"

	"github.com/luminyra/seal"
	"github.com/luminyra/seal/workload"
)

// Authenticate must check the signed token and the current Ward session.
// Roles supplied by the caller are ignored.
type Authenticate func(context.Context, string) (Actor, error)

type handler struct {
	db           *sql.DB
	authenticate Authenticate
	coffer       *Client
	callers      []string
}

// Handler enables the HTTP delegation API for one trusted Coffer origin.
func Handler(db *sql.DB, authenticate Authenticate, cofferOrigin string) (http.Handler, error) {
	coffer, err := NewClient(cofferOrigin)
	if err != nil {
		return nil, err
	}
	return NewHandler(db, authenticate, coffer), nil
}

// NewHandler enables the HTTP delegation API with coffer, the client of the
// Coffer that owns the credentials. With callers, it serves only those
// services, as the caller that github.com/luminyra/seal/workload found in
// the request's context says: 401 without a caller, 403 for another one.
func NewHandler(db *sql.DB, authenticate Authenticate, coffer *Client, callers ...string) http.Handler {
	h := handler{db, authenticate, coffer, callers}
	mux := http.NewServeMux()
	mux.HandleFunc("GET "+Prefix+"identity", h.serve)
	mux.HandleFunc("POST "+Prefix+"grants", h.serve)
	mux.HandleFunc("GET "+Prefix+"grants/{id}", h.serve)
	mux.HandleFunc("DELETE "+Prefix+"grants/{id}", h.serve)
	mux.HandleFunc("POST "+Prefix+"check", h.serve)
	return mux
}

func decode(w http.ResponseWriter, r *http.Request, dst any) error {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16384))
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
			w.WriteHeader(403)
			return
		} else if err != nil {
			w.WriteHeader(401)
			return
		}
	}
	token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !ok || token == "" {
		w.WriteHeader(401)
		return
	}
	a, err := h.authenticate(r.Context(), token)
	if errors.Is(err, ErrDenied) {
		w.WriteHeader(401)
		return
	}
	if err != nil {
		w.WriteHeader(503)
		return
	}
	result, err := h.route(w, r, a, token)
	switch {
	case errors.Is(err, ErrDenied), errors.Is(err, sql.ErrNoRows):
		w.WriteHeader(403)
	case errors.Is(err, ErrInvalid):
		w.WriteHeader(400)
	case err != nil:
		w.WriteHeader(503)
	default:
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(result)
	}
}

func (h handler) route(w http.ResponseWriter, r *http.Request, a Actor, token string) (any, error) {
	ctx := r.Context()
	if err := h.roles(ctx, &a); err != nil {
		return nil, err
	}
	switch r.URL.Path {
	case Prefix + "identity":
		return a, nil
	case Prefix + "grants":
		var input Request
		if err := decode(w, r, &input); err != nil {
			return nil, err
		}
		return h.create(ctx, a, token, input)
	case Prefix + "check":
		var q Check
		if err := decode(w, r, &q); err != nil {
			return nil, err
		}
		return h.check(ctx, a, q)
	default:
		id := r.PathValue("id")
		if !validID(id) {
			return nil, ErrInvalid
		}
		grant, err := h.get(ctx, id)
		if err != nil {
			return nil, err
		}
		if grant.App != a.App || grant.Org != a.Org || !a.Manager || a.Org == "" && grant.Grantor != a.User {
			return nil, ErrDenied
		}
		if r.Method == http.MethodDelete && grant.Revoked == nil {
			_, err = h.db.ExecContext(ctx, "UPDATE ward_delegations SET revoked_at=now(), version=version+1 WHERE id=$1 AND revoked_at IS NULL", id)
			if err != nil {
				return nil, err
			}
			return h.get(ctx, id)
		}
		return grant, nil
	}
}

// A current membership is required even for unexpired tokens. The dedicated
// workload role never confers the right to issue delegations.
func (h handler) roles(ctx context.Context, a *Actor) error {
	var appRoles, orgRoles string
	err := h.db.QueryRowContext(ctx, `
  SELECT COALESCE(ar.roles,''), COALESCE(m.roles,'')
  FROM users u JOIN apps a ON a.pool_id=u.pool_id
  LEFT JOIN app_roles ar ON ar.app_id=a.id AND ar.user_id=u.id
  LEFT JOIN organization_members m ON m.user_id=u.id AND m.organization_id=NULLIF($3,'')::uuid
  WHERE u.id=$1 AND a.id=$2 AND u.status='active'
    AND ($3='' OR m.user_id IS NOT NULL)`, a.User, a.App, a.Org).Scan(&appRoles, &orgRoles)
	if err != nil {
		return err
	}
	has := func(roles, role string) bool { return strings.Contains(" "+roles+" ", " "+role+" ") }
	a.Agent = has(appRoles, "agent")
	a.Manager = !a.Agent && (a.Org == "" || has(orgRoles, "credential_admin"))
	a.Builder = has(appRoles, "sandbox_builder") && (a.Org == "" || has(orgRoles, "sandbox_builder"))
	return nil
}

// Confirm the resource at its owner, forwarding the verified session only
// to the configured origin. Describe must independently require management.
func (h handler) owns(ctx context.Context, token, id string) error {
	req, err := http.NewRequestWithContext(ctx, "GET", h.coffer.base+"/v1/credentials/"+id, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	res, err := h.coffer.http.Do(req)
	if err != nil {
		return ErrUnavailable
	}
	defer res.Body.Close()
	switch res.StatusCode {
	case 200:
		var meta struct {
			ID     string `json:"id"`
			Active bool   `json:"active"`
		}
		if json.NewDecoder(io.LimitReader(res.Body, 16384)).Decode(&meta) != nil {
			return ErrUnavailable
		}
		if meta.ID != id || !meta.Active {
			return ErrDenied
		}
		return nil
	case 401, 403, 404:
		return ErrDenied
	default:
		return ErrUnavailable
	}
}

func (h handler) create(ctx context.Context, a Actor, token string, r Request) (Grant, error) {
	if !a.Manager {
		return Grant{}, ErrDenied
	}
	repo, err := strconv.ParseUint(r.Repository, 10, 63)
	if r.Action != Issues || r.Target != "coffer" || !validID(r.Resource) || !validID(r.Subject) || err != nil || repo == 0 || strconv.FormatUint(repo, 10) != r.Repository || r.Expires.IsZero() {
		return Grant{}, ErrInvalid
	}
	subject := Actor{User: r.Subject, App: a.App, Org: a.Org}
	if err := h.roles(ctx, &subject); err != nil {
		return Grant{}, err
	}
	if !subject.Agent {
		return Grant{}, ErrDenied
	}
	if err := h.owns(ctx, token, r.Resource); err != nil {
		return Grant{}, err
	}
	id := uuid.NewV7().String()
	err = h.db.QueryRowContext(ctx, `INSERT INTO ward_delegations
 (id,app_id,organization_id,grantor,subject,target,resource,action,repository_id,approval_required,expires_at)
 SELECT $1,$2,NULLIF($3,'')::uuid,$4,$5,$6,$7,$8,$9,$10,$11 WHERE $11::timestamptz > clock_timestamp() RETURNING id::text`,
		id, a.App, a.Org, a.User, r.Subject, r.Target, r.Resource, r.Action, r.Repository, r.Approval, r.Expires).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return Grant{}, ErrInvalid
	}
	if err != nil {
		return Grant{}, err
	}
	return h.get(ctx, id)
}

func (h handler) get(ctx context.Context, id string) (g Grant, err error) {
	err = h.db.QueryRowContext(ctx, `SELECT id::text,app_id::text,COALESCE(organization_id::text,''),grantor::text,subject::text,
 target,resource,action,repository_id,approval_required,expires_at,version,revoked_at
 FROM ward_delegations WHERE id=$1`, id).Scan(&g.ID, &g.App, &g.Org, &g.Grantor, &g.Subject, &g.Target, &g.Resource, &g.Action, &g.Repository, &g.Approval, &g.Expires, &g.Version, &g.Revoked)
	return
}

func (h handler) check(ctx context.Context, a Actor, q Check) (Decision, error) {
	d := Decision{ID: uuid.NewV7().String(), Actor: a, Effect: Deny, Reason: "scope_mismatch"}
	if q.Target == "atoll" && q.Action == CreateSandbox && q.Resource != "" && q.Repository == "" && q.GrantID == "" && a.Builder {
		d.Effect, d.Reason, d.Version = Allow, "builder", 1
		return d, nil
	}
	if !a.Agent || !validID(q.GrantID) {
		return d, nil
	}
	g, err := h.get(ctx, q.GrantID)
	if errors.Is(err, sql.ErrNoRows) {
		return d, nil
	}
	if err != nil {
		return d, err
	}
	if a.App != g.App || a.Org != g.Org || g.Subject != a.User || g.Scope != q.Scope {
		return d, nil
	}
	d.Grantor, d.Version = g.Grantor, g.Version
	owner := Actor{App: g.App, Org: g.Org, User: g.Grantor}
	err = h.roles(ctx, &owner)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return d, err
	}
	var expired bool
	if err := h.db.QueryRowContext(ctx, "SELECT expires_at <= clock_timestamp() OR revoked_at IS NOT NULL FROM ward_delegations WHERE id=$1", g.ID).Scan(&expired); err != nil {
		return d, err
	}
	switch {
	case g.Revoked != nil:
		d.Reason = "revoked"
	case expired:
		d.Reason = "expired"
	case !owner.Manager:
		d.Reason = "grantor_removed"
	case g.Approval:
		d.Effect, d.Reason = NeedsApproval, "approval_required"
	default:
		d.Effect, d.Reason = Allow, "delegated"
	}
	return d, nil
}
