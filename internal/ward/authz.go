package ward

import (
	"context"
	"database/sql"
	"errors"
	"uuid"

	"github.com/luminyra/ward/authz"
	"github.com/luminyra/ward/internal/domain/session"
)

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
