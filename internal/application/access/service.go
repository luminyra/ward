// Package access says who has which role: the organizations of a pool, their
// members, and the roles of users in apps. An app's backend decides; ward
// records it and puts it in access tokens.
package access

import (
	"context"
	"uuid"

	"github.com/luminyra/ward/internal/domain/app"
	"github.com/luminyra/ward/internal/domain/org"
	"github.com/luminyra/ward/internal/domain/user"
	"github.com/luminyra/ward/pkg/clock"
	"github.com/luminyra/ward/pkg/page"
)

// Apps finds the app a call is for.
type Apps interface {
	// Get fails with app.ErrNotFound for an unknown app.
	Get(ctx context.Context, id uuid.UUID) (*app.App, error)
}

// Users finds the users who are given roles.
type Users interface {
	// Get fails with user.ErrNotFound for an unknown user.
	Get(ctx context.Context, id uuid.UUID) (*user.User, error)
}

// Service manages organizations and roles. Every method takes the ID of the
// calling app and reaches only its pool's: an organization or a user of
// another pool is not found.
type Service struct {
	Apps  Apps
	Users Users
	Orgs  org.Repository
	Clock clock.Clock
}

// Access is what a user may be in an app.
type Access struct {
	// Roles are those in the app.
	Roles         []string
	Organizations []org.Membership
}

// Create makes an organization in the app's pool.
func (s *Service) Create(ctx context.Context, appID uuid.UUID, name string) (*org.Organization, error) {
	a, err := s.Apps.Get(ctx, appID)
	if err != nil {
		return nil, err
	}
	o, err := org.New(uuid.NewV7(), a.PoolID(), name, s.Clock.Now())
	if err != nil {
		return nil, err
	}
	return o, s.Orgs.Add(ctx, o)
}

// Get returns an organization of the app's pool, or org.ErrNotFound.
func (s *Service) Get(ctx context.Context, appID, orgID uuid.UUID) (*org.Organization, error) {
	a, err := s.Apps.Get(ctx, appID)
	if err != nil {
		return nil, err
	}
	o, err := s.Orgs.Get(ctx, orgID)
	if err != nil {
		return nil, err
	}
	if o.PoolID() != a.PoolID() {
		return nil, org.ErrNotFound
	}
	return o, nil
}

// List returns a page of the organizations of the app's pool, oldest first,
// and the ID to continue after, which is zero on the last page.
func (s *Service) List(ctx context.Context, appID, after uuid.UUID, size int) ([]*org.Organization, uuid.UUID, error) {
	a, err := s.Apps.Get(ctx, appID)
	if err != nil {
		return nil, uuid.UUID{}, err
	}
	return page.Fetch(size, (*org.Organization).ID, func(limit int) ([]*org.Organization, error) {
		return s.Orgs.List(ctx, a.PoolID(), after, limit)
	})
}

// Rename renames an organization.
func (s *Service) Rename(ctx context.Context, appID, orgID uuid.UUID, name string) (*org.Organization, error) {
	o, err := s.Get(ctx, appID, orgID)
	if err != nil {
		return nil, err
	}
	if err := o.Rename(name); err != nil {
		return nil, err
	}
	return o, s.Orgs.Rename(ctx, o)
}

// Delete removes an organization and its memberships.
func (s *Service) Delete(ctx context.Context, appID, orgID uuid.UUID) error {
	if _, err := s.Get(ctx, appID, orgID); err != nil {
		return err
	}
	return s.Orgs.Delete(ctx, orgID)
}

// SetMember adds a user of the pool to the organization with the roles, or
// gives a member those in place of theirs.
func (s *Service) SetMember(ctx context.Context, appID, orgID, userID uuid.UUID, roles []string) (org.Member, error) {
	roles, err := org.ParseRoles(roles)
	if err != nil {
		return org.Member{}, err
	}
	o, err := s.Get(ctx, appID, orgID)
	if err != nil {
		return org.Member{}, err
	}
	if err := s.inPool(ctx, o.PoolID(), userID); err != nil {
		return org.Member{}, err
	}
	return s.Orgs.SetMember(ctx, orgID, org.Member{UserID: userID, Roles: roles, JoinedAt: s.Clock.Now()})
}

// RemoveMember takes a user out of the organization, or fails with
// org.ErrNotMember.
func (s *Service) RemoveMember(ctx context.Context, appID, orgID, userID uuid.UUID) error {
	if _, err := s.Get(ctx, appID, orgID); err != nil {
		return err
	}
	return s.Orgs.RemoveMember(ctx, orgID, userID)
}

// Members returns a page of the organization's members, ordered by user ID,
// and the ID to continue after.
func (s *Service) Members(ctx context.Context, appID, orgID, after uuid.UUID, size int) ([]org.Member, uuid.UUID, error) {
	if _, err := s.Get(ctx, appID, orgID); err != nil {
		return nil, uuid.UUID{}, err
	}
	return page.Fetch(size, func(m org.Member) uuid.UUID { return m.UserID }, func(limit int) ([]org.Member, error) {
		return s.Orgs.Members(ctx, orgID, after, limit)
	})
}

// SetRoles gives a user of the pool the roles in the app, in place of any
// they had, and returns them as kept.
func (s *Service) SetRoles(ctx context.Context, appID, userID uuid.UUID, roles []string) ([]string, error) {
	roles, err := org.ParseRoles(roles)
	if err != nil {
		return nil, err
	}
	a, err := s.Apps.Get(ctx, appID)
	if err != nil {
		return nil, err
	}
	if err := s.inPool(ctx, a.PoolID(), userID); err != nil {
		return nil, err
	}
	return roles, s.Orgs.SetAppRoles(ctx, appID, userID, roles)
}

// Of returns the roles of a user of the pool in the app, and the
// organizations the user belongs to.
func (s *Service) Of(ctx context.Context, appID, userID uuid.UUID) (Access, error) {
	a, err := s.Apps.Get(ctx, appID)
	if err != nil {
		return Access{}, err
	}
	if err := s.inPool(ctx, a.PoolID(), userID); err != nil {
		return Access{}, err
	}
	roles, err := s.Orgs.AppRoles(ctx, appID, userID)
	if err != nil {
		return Access{}, err
	}
	memberships, err := s.Orgs.OfUser(ctx, userID)
	return Access{Roles: roles, Organizations: memberships}, err
}

// inPool fails with user.ErrNotFound unless the user is of the pool.
func (s *Service) inPool(ctx context.Context, poolID, userID uuid.UUID) error {
	u, err := s.Users.Get(ctx, userID)
	if err != nil {
		return err
	}
	if u.PoolID() != poolID {
		return user.ErrNotFound
	}
	return nil
}
