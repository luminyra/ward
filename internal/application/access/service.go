// Package access says who has which role: the organizations of a pool, their
// members, and the roles of users in apps. An app's backend decides; ward
// records it and puts it in access tokens.
package access

import (
	"context"
	"sync"
	"uuid"

	"github.com/luminyra/veto"
	"github.com/luminyra/ward/internal/application/usecase"
	"github.com/luminyra/ward/internal/domain/app"
	"github.com/luminyra/ward/internal/domain/org"
	"github.com/luminyra/ward/internal/domain/user"
	"github.com/luminyra/ward/pkg/clock"
	"github.com/luminyra/ward/pkg/page"
	"github.com/luminyra/writ"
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
//
// Each change is a writ command in a file of its own (create_organization.go,
// set_member.go, ...), built once in usecase.Chain's layers; the methods
// that change something run them. Reads call the repositories directly.
type Service struct {
	Apps  Apps
	Users Users
	Orgs  org.Repository
	Clock clock.Clock
	// Admins keeps the last administrator's role; nil keeps none.
	Admins *Admins
	// Tx runs each command in a transaction, or nil leaves the command to
	// the repositories' own.
	Tx usecase.Transactor
	// Layers are the outermost layers of every command, such as otelwrit's
	// middleware and writ.Log; nil adds none.
	Layers []writ.Layer

	once sync.Once
	cmd  commands
}

type commands struct {
	createOrganization writ.Command[CreateOrganization, *org.Organization]
	renameOrganization writ.Command[RenameOrganization, *org.Organization]
	deleteOrganization writ.Command[DeleteOrganization, struct{}]
	setMember          writ.Command[SetMember, org.Member]
	removeMember       writ.Command[RemoveMember, struct{}]
	setRoles           writ.Command[SetRoles, []string]
}

// commands builds the commands on first use, once the fields are set.
func (s *Service) commands() *commands {
	s.once.Do(func() {
		layers := usecase.Chain(s.Layers, s.Tx)
		s.cmd = commands{
			createOrganization: writ.NewCommand("access.CreateOrganization", createOrganization{s}, layers...),
			renameOrganization: writ.NewCommand("access.RenameOrganization", renameOrganization{s}, layers...),
			deleteOrganization: writ.NewCommand("access.DeleteOrganization", deleteOrganization{s}, layers...),
			setMember:          writ.NewCommand("access.SetMember", setMember{s}, layers...),
			removeMember:       writ.NewCommand("access.RemoveMember", removeMember{s}, layers...),
			setRoles:           writ.NewCommand("access.SetRoles", setRoles{s}, layers...),
		}
	})
	return &s.cmd
}

// Access is what a user may be in an app.
type Access struct {
	// Roles are those in the app.
	Roles         []string
	Organizations []org.Membership
}

// Create makes an organization in the app's pool.
func (s *Service) Create(ctx context.Context, appID uuid.UUID, name string) (*org.Organization, error) {
	return s.commands().createOrganization.Handle(ctx, CreateOrganization{AppID: appID, Name: name})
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
	return s.commands().renameOrganization.Handle(ctx, RenameOrganization{AppID: appID, OrgID: orgID, Name: name})
}

// Delete removes an organization and its memberships.
func (s *Service) Delete(ctx context.Context, appID, orgID uuid.UUID) error {
	_, err := s.commands().deleteOrganization.Handle(ctx, DeleteOrganization{AppID: appID, OrgID: orgID})
	return err
}

// SetMember adds a user of the pool to the organization with the roles, or
// gives a member those in place of theirs.
func (s *Service) SetMember(ctx context.Context, appID, orgID, userID uuid.UUID, roles []string) (org.Member, error) {
	return s.commands().setMember.Handle(ctx, SetMember{AppID: appID, OrgID: orgID, UserID: userID, Roles: roles})
}

// RemoveMember takes a user out of the organization, or fails with
// org.ErrNotMember.
func (s *Service) RemoveMember(ctx context.Context, appID, orgID, userID uuid.UUID) error {
	_, err := s.commands().removeMember.Handle(ctx, RemoveMember{AppID: appID, OrgID: orgID, UserID: userID})
	return err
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
	return s.commands().setRoles.Handle(ctx, SetRoles{AppID: appID, UserID: userID, Roles: roles})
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

// WithRoles returns a page of the app's users who may sign in and hold any of
// the roles in the app, ordered by user ID, and the ID to continue after.
func (s *Service) WithRoles(ctx context.Context, appID uuid.UUID, roles []string, after uuid.UUID, size int) ([]org.UserRoles, uuid.UUID, error) {
	roles, err := org.ParseRoles(roles)
	if err == nil && len(roles) == 0 {
		err = veto.Field("roles", roles, veto.MinItems[string](1))
	}
	if err != nil {
		return nil, uuid.UUID{}, err
	}
	return page.Fetch(size, func(u org.UserRoles) uuid.UUID { return u.UserID }, func(limit int) ([]org.UserRoles, error) {
		return s.Orgs.UsersWithRoles(ctx, appID, roles, after, limit)
	})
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
