package ward

import (
	"context"
	"database/sql"
	"errors"
	"net/netip"
	"uuid"

	"github.com/luminyra/seal/workload"
	"github.com/luminyra/ward/authz"
	"github.com/luminyra/ward/internal/adapter/jwt"
	"github.com/luminyra/ward/internal/domain/machine"
	"github.com/luminyra/ward/internal/domain/session"
	"github.com/luminyra/ward/internal/port/rpc"
)

// authenticateAuthz authenticates the callers of the delegation API: people
// by their live session, and machines, which have none, by their token. The
// handler reads whether the machine, its key and its owner are still good.
//
// A platform service that proved who it is asks on behalf of many callers,
// each of them often, so its lookups count against services, per caller,
// apart from what that caller spends at ward itself. Everyone else, such as
// a client that reaches this API without a service identity, is held to the
// public budget.
func authenticateAuthz(db *sql.DB, users *rpc.Rejections, machines *jwt.Verifier, public, services rpc.Limiter) authz.Authenticate {
	return func(ctx context.Context, token string) (authz.Actor, error) {
		check := rpc.AccessCheck(public, netip.Addr{})
		if caller, ok := workload.CallerOf(ctx); ok && caller.Service != "" {
			check = rpc.ServiceAccessCheck(services, caller.Service)
		}
		if jwt.IsMachineToken(token) {
			who, err := machines.VerifyMachine(ctx, token)
			if errors.Is(err, session.ErrInvalidAccessToken) {
				return authz.Actor{}, authz.ErrDenied
			}
			if err != nil {
				return authz.Actor{}, err
			}
			if rpc.IsRateLimited(check(who.MachineID)) {
				return authz.Actor{}, authz.ErrRateLimited
			}
			a := authz.Actor{App: who.AppID.String(), User: machine.FormatID(who.MachineID), Kind: authz.KindMachine, Key: who.KeyID}
			if who.OrgID != (uuid.UUID{}) {
				a.Org = who.OrgID.String()
			}
			return a, nil
		}
		who, err := users.Authenticate(ctx, token, check)
		switch {
		case errors.Is(err, session.ErrInvalidAccessToken):
			return authz.Actor{}, authz.ErrDenied
		case rpc.IsRateLimited(err):
			return authz.Actor{}, authz.ErrRateLimited
		case err != nil:
			return authz.Actor{}, err
		}
		return authzActor(ctx, db, who)
	}
}

// authzActor returns the delegation API's actor of who, an authenticated
// access token, from its live session. The token's organization must match
// the session's, so that a token from before a switch gives no access to
// the new organization; a session that ended since who was authenticated
// is denied, like any other.
func authzActor(ctx context.Context, db *sql.DB, who session.Identity) (authz.Actor, error) {
	var org string
	err := db.QueryRowContext(ctx, "SELECT COALESCE(organization_id::text,'') FROM sessions WHERE id=$1 AND ended_at IS NULL", who.SessionID).Scan(&org)
	if errors.Is(err, sql.ErrNoRows) {
		return authz.Actor{}, authz.ErrDenied
	}
	if err != nil {
		return authz.Actor{}, err
	}
	var tokenOrg string
	if who.OrgID != (uuid.UUID{}) {
		tokenOrg = who.OrgID.String()
	}
	if tokenOrg != org {
		return authz.Actor{}, authz.ErrDenied
	}
	return authz.Actor{App: who.AppID.String(), User: who.UserID.String(), Org: org, Session: who.SessionID.String()}, nil
}
