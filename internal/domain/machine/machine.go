// Package machine holds an app's machines: principals that are not people,
// such as AI agents, bots and job executors, that call the app's services
// as themselves. A machine signs in with no person present, by signing an
// assertion with a private key whose public half ward keeps, and gets
// short-lived access tokens whose subject tells it from a user.
package machine

import (
	"errors"
	"regexp"
	"slices"
	"strings"
	"time"
	"uuid"

	"github.com/luminyra/veto"
	"github.com/luminyra/ward/internal/domain/org"
)

// IDPrefix starts every machine's ID, the subject of its access tokens, so
// that a receiver tells a machine from a user, whose ID is a bare UUID,
// without asking ward.
const IDPrefix = "machine_"

// The errors of machines and their keys.
var (
	// ErrNotFound means there is no such machine of the app, or of the user
	// who asks.
	ErrNotFound = errors.New("machine: not found")
	// ErrKeyNotFound means the machine has no such key.
	ErrKeyNotFound = errors.New("machine: key not found")
	// ErrKeyExists means the machine has the key already.
	ErrKeyExists = errors.New("machine: key registered already")
	// ErrTooManyKeys means the machine has MaxKeys already.
	ErrTooManyKeys = errors.New("machine: too many keys")
	// ErrInvalidEnrollment means an enrollment code is unknown, used or
	// expired.
	ErrInvalidEnrollment = errors.New("machine: invalid enrollment code")
	// ErrInvalidAssertion means an assertion is not one that a key of an
	// enabled machine signed, once and lately, for this ward.
	ErrInvalidAssertion = errors.New("machine: invalid client assertion")
	// ErrReplayed means an assertion's ID was used before.
	ErrReplayed = errors.New("machine: assertion replayed")
	// ErrInvalidScope means a token was asked for a scope that the machine
	// does not have.
	ErrInvalidScope = errors.New("machine: scope not granted")
)

const (
	maxName   = 100
	maxScopes = 20
	// MaxKeys bounds the keys of one machine.
	MaxKeys = 10
)

var (
	kindPattern = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,31}$`)
	// A scope is an OAuth scope-token, RFC 6749 section 3.3, of at most 128
	// characters.
	scopePattern = regexp.MustCompile(`^[\x21\x23-\x5b\x5d-\x7e]{1,128}$`)
)

// FormatID returns the ID of the machine whose UUID is id.
func FormatID(id uuid.UUID) string { return IDPrefix + id.String() }

// ParseID returns the UUID of a machine ID, or ErrNotFound for a string that
// is not one.
func ParseID(s string) (uuid.UUID, error) {
	rest, ok := strings.CutPrefix(s, IDPrefix)
	if !ok {
		return uuid.UUID{}, ErrNotFound
	}
	id, err := uuid.Parse(rest)
	if err != nil || id.String() != rest {
		return uuid.UUID{}, ErrNotFound
	}
	return id, nil
}

// IsID reports whether s has the form of a machine's ID.
func IsID(s string) bool {
	_, err := ParseID(s)
	return err == nil
}

// Machine is a principal of an app that is not a person.
type Machine struct {
	id      uuid.UUID
	appID   uuid.UUID
	poolID  uuid.UUID
	kind    string
	name    string
	ownerID uuid.UUID
	orgID   uuid.UUID
	Grants
	disabled  bool
	createdAt time.Time
	updatedAt time.Time
	keys      []*Key
}

// Grants is what a machine's tokens may carry: its roles in the app and in
// its organization, and the scopes it may ask for.
type Grants struct {
	Roles    []string
	OrgRoles []string
	Scopes   []string
}

// New is what a new machine is made of. OwnerID and OrgID are zero for none.
type New struct {
	ID      uuid.UUID
	AppID   uuid.UUID
	PoolID  uuid.UUID
	Kind    string
	Name    string
	OwnerID uuid.UUID
	OrgID   uuid.UUID
	Grants  Grants
}

// Create checks n and makes an enabled machine without keys.
func Create(n New, now time.Time) (*Machine, error) {
	m := &Machine{
		id: n.ID, appID: n.AppID, poolID: n.PoolID, kind: n.Kind, ownerID: n.OwnerID, orgID: n.OrgID,
		createdAt: now, updatedAt: now,
	}
	kindErr := veto.Field("kind", n.Kind, veto.Required, veto.NewRule("MACHINE_KIND",
		"must be 1 to 32 lowercase letters, digits, _ or -, starting with a letter, such as agent", kindPattern.MatchString))
	if err := veto.All(kindErr, m.Update(n.Name, n.Grants, now)); err != nil {
		return nil, err
	}
	return m, nil
}

// Restore rebuilds a stored machine. Only repositories call it.
func Restore(n New, disabled bool, createdAt, updatedAt time.Time, keys []*Key) *Machine {
	return &Machine{
		id: n.ID, appID: n.AppID, poolID: n.PoolID, kind: n.Kind, name: n.Name, ownerID: n.OwnerID, orgID: n.OrgID,
		Grants: n.Grants, disabled: disabled, createdAt: createdAt, updatedAt: updatedAt, keys: keys,
	}
}

// Update gives the machine this name and these grants in place of its own:
// a name of 1 to 100 printable characters, up to 20 roles in each place, as
// a user has, organization roles only for a machine of an organization, and
// up to 20 OAuth scopes.
func (m *Machine) Update(name string, g Grants, now time.Time) error {
	name = strings.TrimSpace(name)
	nameErr := veto.Field("display_name", name, veto.Required, veto.MaxRunes(maxName), veto.Printable)
	roles, rolesErr := org.ParseRolesOf("roles", g.Roles)
	orgRoles, orgRolesErr := org.ParseRolesOf("organization_roles", g.OrgRoles)
	if orgRolesErr == nil && len(orgRoles) > 0 && m.orgID == (uuid.UUID{}) {
		orgRolesErr = veto.Field("organization_roles", orgRoles, func([]string) error {
			return veto.Fail("NO_ORGANIZATION", "need an organization_id")
		})
	}
	scopes, scopesErr := parseScopes(g.Scopes)
	if err := veto.All(nameErr, rolesErr, orgRolesErr, scopesErr); err != nil {
		return err
	}
	m.name, m.Grants, m.updatedAt = name, Grants{Roles: roles, OrgRoles: orgRoles, Scopes: scopes}, now
	return nil
}

// parseScopes checks and sorts scopes, dropping repeats.
func parseScopes(scopes []string) ([]string, error) {
	unique := slices.Compact(slices.Sorted(slices.Values(scopes)))
	rule := veto.NewRule("SCOPE", "must be OAuth scopes of at most 128 printable characters without spaces, quotes or backslashes",
		scopePattern.MatchString)
	violations := []error{veto.Field("scopes", unique, veto.MaxItems[string](maxScopes))}
	for _, s := range unique {
		violations = append(violations, veto.Field("scopes", s, rule))
	}
	if err := veto.All(violations...); err != nil {
		return nil, err
	}
	return unique, nil
}

// Disable stops the machine getting tokens.
func (m *Machine) Disable(now time.Time) {
	if !m.disabled {
		m.disabled, m.updatedAt = true, now
	}
}

// Enable lets a disabled machine get tokens again.
func (m *Machine) Enable(now time.Time) {
	if m.disabled {
		m.disabled, m.updatedAt = false, now
	}
}

// GrantScopes returns those of want that the machine may ask for, or all of its
// own when want is empty, or fails with ErrInvalidScope.
func (m *Machine) GrantScopes(want []string) ([]string, error) {
	if len(want) == 0 {
		return slices.Clone(m.Scopes), nil
	}
	granted := slices.Compact(slices.Sorted(slices.Values(want)))
	for _, s := range granted {
		if !slices.Contains(m.Scopes, s) {
			return nil, ErrInvalidScope
		}
	}
	return granted, nil
}

// Key returns the key with the ID, or nil.
func (m *Machine) Key(id string) *Key {
	for _, k := range m.keys {
		if k.ID == id {
			return k
		}
	}
	return nil
}

func (m *Machine) ID() uuid.UUID { return m.id }

// PublicID is the machine's ID as clients and tokens name it.
func (m *Machine) PublicID() string     { return FormatID(m.id) }
func (m *Machine) AppID() uuid.UUID     { return m.appID }
func (m *Machine) PoolID() uuid.UUID    { return m.poolID }
func (m *Machine) Kind() string         { return m.kind }
func (m *Machine) Name() string         { return m.name }
func (m *Machine) OwnerID() uuid.UUID   { return m.ownerID }
func (m *Machine) OrgID() uuid.UUID     { return m.orgID }
func (m *Machine) Disabled() bool       { return m.disabled }
func (m *Machine) CreatedAt() time.Time { return m.createdAt }
func (m *Machine) UpdatedAt() time.Time { return m.updatedAt }
func (m *Machine) Keys() []*Key         { return slices.Clone(m.keys) }
func (m *Machine) KeyIDs() []string     { return keyIDs(m.keys) }

func keyIDs(keys []*Key) []string {
	ids := make([]string, len(keys))
	for i, k := range keys {
		ids[i] = k.ID
	}
	return ids
}
