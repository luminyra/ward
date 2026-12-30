package ward

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"slices"

	"github.com/luminyra/seal"
	"github.com/luminyra/seal/pass"
	"github.com/luminyra/ward/event"
)

// Identity is who a request is of: the user of a verified access token, or
// of the identity headers a gateway signed.
type Identity struct {
	// AppID is the app the token was given to, its audience.
	AppID string
	// Issuer is ward's public URL, the token's iss.
	Issuer string
	// UserID is the user's ID, the key of an app's own data about them.
	UserID string
	// SessionID names the session, as session.ended does.
	SessionID string

	// The user's address, number and username, empty without one, and
	// always empty behind a gateway, whose headers carry none. ward lets
	// users sign in before they verify, so check the flags where it matters.
	Email         string
	EmailVerified bool
	Username      string
	Phone         string
	PhoneVerified bool

	// DeviceID and Platform are those of the session, as its client told. A
	// session whose client named no device has its SessionID as DeviceID, so
	// that each session is a device of its own.
	DeviceID string
	Platform string

	// Roles are the user's in the app. OrganizationID names the organization
	// the session speaks for, and OrganizationRoles the user's roles in it.
	Roles             []string
	OrganizationID    string
	OrganizationRoles []string

	// Scopes are those the token grants.
	Scopes []string
	// AuthMethod says how the gateway in front authenticated the caller,
	// "jwt" for an access token.
	AuthMethod string
	// ClientIP is the end user's address, as a gateway reported it, and
	// empty otherwise.
	ClientIP string

	// MachineKind is the kind of a machine, such as agent, and OwnerID the
	// user who owns it, empty when its app does. Both are empty for a user,
	// and behind a gateway, whose headers carry neither: IsMachine tells a
	// machine by its ID alone.
	MachineKind string
	OwnerID     string
}

// MachinePrefix starts the ID of every machine: a principal that is not a
// person, such as an AI agent, a bot or an executor. A user's ID is a bare
// UUID.
const MachinePrefix = event.MachinePrefix

// IsMachine reports whether the caller is one of the app's machines rather
// than a person, by its ID, which works behind a gateway too. A machine has
// no session, and its DeviceID is the ID of the key it signed in with.
func (id Identity) IsMachine() bool { return IsMachineID(id.UserID) }

// DisplayName returns the username, falling back to the email address.
// Both may be absent, for example behind a gateway.
func (id Identity) DisplayName() string { return cmp.Or(id.Username, id.Email) }

// IsMachineID reports whether a subject, a member of a conversation or any
// other ID that ward gave names a machine.
func IsMachineID(id string) bool { return event.IsMachine(id) }

// The claims of a ward access token that IdentityOf reads besides those of
// pass.FromClaims.
const (
	claimEmail         = "email"
	claimEmailVerified = "email_verified"
	claimUsername      = "preferred_username"
	claimPhone         = "phone_number"
	claimPhoneVerified = "phone_number_verified"
	claimMachineKind   = "machine_kind"
	claimOwner         = "owner_id"
)

// IdentityOf returns who verified claims are of. It reads the claims as
// pass.FromClaims does, the one mapping that gateways sign too: AppID from
// the first aud, SessionID from sid, DeviceID from device_id or else sid,
// and so on; and the user's address, number and username besides. A claim
// of the wrong JSON type is an error.
func IdentityOf(c *seal.Claims) (Identity, error) {
	p, err := pass.FromClaims(c)
	if err != nil {
		return Identity{}, err
	}
	id := IdentityFromPass(p)
	for name, field := range map[string]any{
		claimEmail: &id.Email, claimEmailVerified: &id.EmailVerified, claimUsername: &id.Username,
		claimPhone: &id.Phone, claimPhoneVerified: &id.PhoneVerified,
		claimMachineKind: &id.MachineKind, claimOwner: &id.OwnerID,
	} {
		raw, ok := c.Raw[name]
		if !ok || string(raw) == "null" {
			continue
		}
		if err := json.Unmarshal(raw, field); err != nil {
			return Identity{}, fmt.Errorf("ward: the %s claim: %w", name, err)
		}
	}
	return id, nil
}

// IdentityFromPass returns the identity that a gateway signed.
func IdentityFromPass(p pass.Identity) Identity {
	return Identity{
		AppID: p.App, Issuer: p.Issuer, UserID: p.Subject, SessionID: p.Session,
		DeviceID: p.Device, Platform: p.Platform,
		Roles: slices.Clone(p.Roles), OrganizationID: p.Org, OrganizationRoles: slices.Clone(p.OrgRoles),
		Scopes: slices.Clone(p.Scopes), AuthMethod: p.AuthMethod, ClientIP: p.ClientIP,
	}
}

// Pass returns id as a gateway signs it, for a gateway that verified the
// token and passes the identity on in Identity-* headers with a
// pass.Signer. The address, number and username are left out.
func (id Identity) Pass() pass.Identity {
	return pass.Identity{
		Issuer: id.Issuer, Subject: id.UserID, App: id.AppID, Session: id.SessionID,
		Device: id.DeviceID, Platform: id.Platform,
		Roles: slices.Clone(id.Roles), Org: id.OrganizationID, OrgRoles: slices.Clone(id.OrganizationRoles),
		Scopes: slices.Clone(id.Scopes), AuthMethod: id.AuthMethod, ClientIP: id.ClientIP,
	}
}

type identityKey struct{}

// withIdentity returns ctx carrying id for FromContext.
func withIdentity(ctx context.Context, id Identity) context.Context {
	return context.WithValue(ctx, identityKey{}, id)
}

// FromContext returns who the verified request of ctx is of: as a Verifier
// left it, or else as a pass.Verifier or a seal verifier did. It reports
// false when the request was not verified, or its claims do not map.
func FromContext(ctx context.Context) (Identity, bool) {
	if id, ok := ctx.Value(identityKey{}).(Identity); ok {
		return id, true
	}
	if p, ok := pass.FromContext(ctx); ok {
		return IdentityFromPass(p), true
	}
	claims, ok := seal.FromContext(ctx)
	if !ok {
		return Identity{}, false
	}
	id, err := IdentityOf(claims)
	return id, err == nil
}

// UserFromContext returns a verified identity only for a user with a
// nonempty ID. The caller still decides which roles the operation requires.
func UserFromContext(ctx context.Context) (Identity, bool) {
	id, ok := FromContext(ctx)
	if !ok || id.UserID == "" || id.IsMachine() {
		return Identity{}, false
	}
	return id, true
}
