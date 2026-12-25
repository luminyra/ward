// Package org holds the organizations of a pool, and the roles that users
// have in them and in apps. Ward keeps who has which role; what a role
// allows is the app's business.
package org

import (
	"context"
	"errors"
	"regexp"
	"slices"
	"strings"
	"time"
	"uuid"

	"github.com/luminyra/veto"
)

// ErrNotFound means there is no such organization in the pool, and
// ErrNotMember that the user does not belong to it.
var (
	ErrNotFound  = errors.New("org: organization not found")
	ErrNotMember = errors.New("org: not a member of the organization")
)

const (
	maxName = 100
	// maxRoles bounds the roles of one user in one place, which travel in
	// access tokens.
	maxRoles = 20
)

var rolePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9_.:-]{0,63}$`)

// Organization is a group of the users of a pool, such as a customer of a
// business app.
type Organization struct {
	id        uuid.UUID
	poolID    uuid.UUID
	name      string
	createdAt time.Time
}

// New creates an organization without members.
func New(id, poolID uuid.UUID, name string, now time.Time) (*Organization, error) {
	o := &Organization{id: id, poolID: poolID, createdAt: now}
	return o, o.Rename(name)
}

// Restore rebuilds a stored organization. Only repositories call it.
func Restore(id, poolID uuid.UUID, name string, createdAt time.Time) *Organization {
	return &Organization{id: id, poolID: poolID, name: name, createdAt: createdAt}
}

// Rename sets the name, of 1 to 100 printable characters.
func (o *Organization) Rename(name string) error {
	name = strings.TrimSpace(name)
	err := veto.Field("name", name, veto.Required, veto.MaxRunes(maxName), veto.Printable)
	if err != nil {
		return err
	}
	o.name = name
	return nil
}

func (o *Organization) ID() uuid.UUID        { return o.id }
func (o *Organization) PoolID() uuid.UUID    { return o.poolID }
func (o *Organization) Name() string         { return o.name }
func (o *Organization) CreatedAt() time.Time { return o.createdAt }

// Member is a user in an organization.
type Member struct {
	UserID   uuid.UUID
	Roles    []string
	JoinedAt time.Time
}

// Membership is an organization as one of its members belongs to it.
type Membership struct {
	Organization *Organization
	Roles        []string
}

// UserRoles is a user with the roles they hold in an app.
type UserRoles struct {
	UserID uuid.UUID
	Roles  []string
}

// ParseRoles checks and sorts role names, dropping repeats: up to 20, each a
// lowercase word such as admin or billing:read. Its violations name the field
// roles.
func ParseRoles(roles []string) ([]string, error) {
	return ParseRolesOf("roles", roles)
}

// ParseRolesOf is ParseRoles whose violations name field.
func ParseRolesOf(field string, roles []string) ([]string, error) {
	unique := slices.Compact(slices.Sorted(slices.Values(roles)))
	rule := veto.NewRule("ROLE", "must be lowercase letters, digits and _.:- of at most 64 characters, such as admin",
		rolePattern.MatchString)
	violations := []error{veto.Field(field, unique, veto.MaxItems[string](maxRoles))}
	for _, role := range unique {
		violations = append(violations, veto.Field(field, role, rule))
	}
	if err := veto.All(violations...); err != nil {
		return nil, err
	}
	return unique, nil
}

// Repository keeps organizations, their members and the roles of users in
// apps. A user or app that is deleted takes its rows with it.
type Repository interface {
	Add(ctx context.Context, o *Organization) error
	// Get fails with ErrNotFound for an unknown organization.
	Get(ctx context.Context, id uuid.UUID) (*Organization, error)
	// Rename saves the organization's name.
	Rename(ctx context.Context, o *Organization) error
	// Delete removes the organization and its memberships.
	Delete(ctx context.Context, id uuid.UUID) error
	// List returns up to limit organizations of the pool, oldest first, after
	// the one with the ID, or from the start for the zero ID.
	List(ctx context.Context, poolID, after uuid.UUID, limit int) ([]*Organization, error)

	// SetMember makes the user a member with the roles, or gives a member
	// those in place of theirs.
	SetMember(ctx context.Context, orgID uuid.UUID, m Member) (Member, error)
	// RemoveMember fails with ErrNotMember for a user who is none.
	RemoveMember(ctx context.Context, orgID, userID uuid.UUID) error
	// Members returns up to limit members ordered by user ID, after that of
	// the ID.
	Members(ctx context.Context, orgID, after uuid.UUID, limit int) ([]Member, error)
	// MemberRoles fails with ErrNotMember for a user who is none.
	MemberRoles(ctx context.Context, orgID, userID uuid.UUID) ([]string, error)
	// OfUser returns the user's memberships, oldest organization first.
	OfUser(ctx context.Context, userID uuid.UUID) ([]Membership, error)

	// SetAppRoles gives the user the roles in the app in place of theirs.
	SetAppRoles(ctx context.Context, appID, userID uuid.UUID, roles []string) error
	// LockAppRoles returns the roles in the app of each of its users who may
	// sign in, and holds off other callers until the transaction ends.
	LockAppRoles(ctx context.Context, appID uuid.UUID) (map[uuid.UUID][]string, error)
	// UsersWithRoles returns up to limit of the app's users who may sign in and
	// hold any of the roles in it, ordered by user ID, after that of the ID.
	UsersWithRoles(ctx context.Context, appID uuid.UUID, roles []string, after uuid.UUID, limit int) ([]UserRoles, error)
	// AppRoles returns the user's roles in the app, which may be none.
	AppRoles(ctx context.Context, appID, userID uuid.UUID) ([]string, error)
}
