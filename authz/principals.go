package authz

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"strings"
	"uuid"
)

const machinePrefix = "machine_"

// The role of accounts that act under delegations, that of an organization's
// credential administrators and that of those who may create sandboxes.
const (
	roleAgent   = "agent"
	roleManager = "credential_admin"
	roleBuilder = "sandbox_builder"
)

// caller returns the machine that a, a verified token's actor, stands for.
// The token must be of a key the machine still has and of the organization
// it is still in, and the machine must be active.
func (h handler) caller(ctx context.Context, a Actor) (Principal, error) {
	p, err := h.machine(ctx, a.App, a.User)
	if err != nil {
		return p, err
	}
	var key bool
	err = h.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM machine_keys
  WHERE machine_id=$1 AND id=$2 AND (expires_at IS NULL OR expires_at>clock_timestamp()))`,
		strings.TrimPrefix(a.User, machinePrefix), a.Key).Scan(&key)
	if err != nil {
		return p, err
	}
	if !key || !p.Active || p.Org != a.Org {
		return p, ErrDenied
	}
	return p, nil
}

// principals returns self and those of ids that self may know of.
func (h handler) principals(ctx context.Context, self Principal, ids []string) (Principals, error) {
	out := Principals{Caller: self, Principals: map[string]Principal{}}
	if len(ids) > MaxPrincipals {
		return out, ErrInvalid
	}
	for _, id := range ids {
		if !validID(strings.TrimPrefix(id, machinePrefix)) {
			return out, ErrInvalid
		}
		if _, done := out.Principals[id]; done {
			continue
		}
		var p Principal
		var err error
		if strings.HasPrefix(id, machinePrefix) {
			p, err = h.machine(ctx, self.App, id)
		} else {
			p, err = h.user(ctx, self.App, self.Org, id)
		}
		if errors.Is(err, sql.ErrNoRows) || err == nil && !knows(self, p) {
			continue
		}
		if err != nil {
			return out, err
		}
		out.Principals[id] = p
	}
	return out, nil
}

// knows reports whether self may learn of p, a principal of the same app.
func knows(self, p Principal) bool {
	if p.Org != self.Org {
		return false
	}
	if self.Org != "" || p.ID == self.ID {
		return true
	}
	owner := self.ID
	if self.Kind == KindMachine {
		owner = self.Owner
	}
	return owner != "" && (p.ID == owner || p.Kind == KindMachine && p.Owner == owner)
}

// user returns a user of the app, as a member of org unless org is empty. A
// user who is not a member is sql.ErrNoRows, as is one who does not exist.
func (h handler) user(ctx context.Context, app, org, id string) (Principal, error) {
	p := Principal{ID: id, Kind: KindUser, App: app, Org: org}
	var roles, orgRoles string
	err := h.db.QueryRowContext(ctx, `
  SELECT u.display_name, u.status='active', COALESCE(ar.roles,''), COALESCE(m.roles,'')
  FROM users u JOIN apps a ON a.pool_id=u.pool_id
  LEFT JOIN app_roles ar ON ar.app_id=a.id AND ar.user_id=u.id
  LEFT JOIN organization_members m ON m.user_id=u.id AND m.organization_id=NULLIF($3,'')::uuid
  WHERE u.id=$1 AND a.id=$2 AND ($3='' OR m.user_id IS NOT NULL)`, id, app, org).Scan(&p.Name, &p.Active, &roles, &orgRoles)
	if err != nil {
		return p, err
	}
	p.Roles, p.OrgRoles = strings.Fields(roles), strings.Fields(orgRoles)
	if p.Active {
		p.Agent = slices.Contains(p.Roles, roleAgent)
		p.Manager = !p.Agent && (org == "" || slices.Contains(p.OrgRoles, roleManager))
		p.Builder = p.builds()
	}
	return p, nil
}

// machine returns a machine of the app. It is an agent and never a manager,
// whatever its roles say.
func (h handler) machine(ctx context.Context, app, id string) (Principal, error) {
	p := Principal{ID: id, Kind: KindMachine, App: app}
	key, err := uuid.Parse(strings.TrimPrefix(id, machinePrefix))
	if err != nil {
		return p, ErrInvalid
	}
	var roles, orgRoles string
	var disabled bool
	err = h.db.QueryRowContext(ctx, `
  SELECT m.display_name, m.kind, m.disabled, m.owner_id IS NULL OR COALESCE(u.status='active',false),
    COALESCE(m.owner_id::text,''), COALESCE(m.organization_id::text,''), m.roles, m.organization_roles
  FROM machines m LEFT JOIN users u ON u.id=m.owner_id
  WHERE m.id=$1 AND m.app_id=$2`, key.String(), app).Scan(&p.Name, &p.MachineKind, &disabled, &p.OwnerActive, &p.Owner, &p.Org, &roles, &orgRoles)
	if err != nil {
		return p, err
	}
	p.Roles, p.OrgRoles = strings.Fields(roles), strings.Fields(orgRoles)
	if p.Active = !disabled && p.OwnerActive; p.Active {
		p.Agent, p.Builder = true, p.builds()
	}
	return p, nil
}

func (p Principal) builds() bool {
	return slices.Contains(p.Roles, roleBuilder) && (p.Org == "" || slices.Contains(p.OrgRoles, roleBuilder))
}
