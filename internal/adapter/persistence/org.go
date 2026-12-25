package persistence

import (
	"context"
	"errors"
	"strings"
	"time"
	"uuid"

	"github.com/luminyra/cask"
	"github.com/luminyra/ward/internal/domain/org"
)

type organizationPO struct {
	ID        uuid.UUID `db:"id,pk"`
	PoolID    uuid.UUID `db:"pool_id"`
	Name      string    `db:"name"`
	CreatedAt time.Time `db:"created_at"`
}

func (po organizationPO) toDomain() *org.Organization {
	return org.Restore(po.ID, po.PoolID, po.Name, po.CreatedAt)
}

type memberPO struct {
	UserID   uuid.UUID `db:"user_id"`
	Roles    string    `db:"roles"`
	JoinedAt time.Time `db:"joined_at"`
}

func (po memberPO) toDomain() org.Member {
	return org.Member{UserID: po.UserID, Roles: strings.Fields(po.Roles), JoinedAt: po.JoinedAt}
}

type membershipPO struct {
	ID        uuid.UUID `db:"id"`
	PoolID    uuid.UUID `db:"pool_id"`
	Name      string    `db:"name"`
	CreatedAt time.Time `db:"created_at"`
	Roles     string    `db:"roles"`
}

type rolesPO struct {
	Roles string `db:"roles"`
}

// OrgRepository implements org.Repository.
type OrgRepository struct {
	db   *cask.DB
	orgs *cask.Table[organizationPO]
}

// NewOrgRepository keeps organizations and roles in db.
func NewOrgRepository(db *cask.DB) *OrgRepository {
	return &OrgRepository{db: db, orgs: db.Table[organizationPO]("organizations")}
}

func (r *OrgRepository) Add(ctx context.Context, o *org.Organization) error {
	return r.orgs.Insert(ctx, &organizationPO{ID: o.ID(), PoolID: o.PoolID(), Name: o.Name(), CreatedAt: o.CreatedAt()})
}

func (r *OrgRepository) Get(ctx context.Context, id uuid.UUID) (*org.Organization, error) {
	po, err := r.orgs.First(ctx, cask.Args{"id": id})
	if errors.Is(err, cask.ErrNotFound) {
		return nil, org.ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return po.toDomain(), nil
}

func (r *OrgRepository) Rename(ctx context.Context, o *org.Organization) error {
	_, err := r.db.Exec(ctx, `UPDATE organizations SET name = @name WHERE id = @id`, cask.Args{"id": o.ID(), "name": o.Name()})
	return err
}

func (r *OrgRepository) Delete(ctx context.Context, id uuid.UUID) error {
	_, err := r.orgs.DeleteWhere(ctx, cask.Args{"id": id})
	return err
}

// List orders by ID, which is made from the time of creation.
func (r *OrgRepository) List(ctx context.Context, poolID, after uuid.UUID, limit int) ([]*org.Organization, error) {
	pos, err := r.db.List[organizationPO](ctx, `
		SELECT id, pool_id, name, created_at FROM organizations
		WHERE pool_id = @pool AND id > @after ORDER BY id LIMIT @limit`,
		cask.Args{"pool": poolID, "after": after, "limit": limit})
	if err != nil {
		return nil, err
	}
	found := make([]*org.Organization, len(pos))
	for i, po := range pos {
		found[i] = po.toDomain()
	}
	return found, nil
}

func (r *OrgRepository) SetMember(ctx context.Context, orgID uuid.UUID, m org.Member) (org.Member, error) {
	po, err := r.db.Get[memberPO](ctx, `
		INSERT INTO organization_members (organization_id, user_id, roles, joined_at)
		VALUES (@org, @user, @roles, @joined)
		ON CONFLICT (organization_id, user_id) DO UPDATE SET roles = excluded.roles
		RETURNING user_id, roles, joined_at`,
		cask.Args{"org": orgID, "user": m.UserID, "roles": strings.Join(m.Roles, " "), "joined": m.JoinedAt})
	if err != nil {
		return org.Member{}, err
	}
	return po.toDomain(), nil
}

func (r *OrgRepository) RemoveMember(ctx context.Context, orgID, userID uuid.UUID) error {
	res, err := r.db.Exec(ctx, `DELETE FROM organization_members WHERE organization_id = @org AND user_id = @user`,
		cask.Args{"org": orgID, "user": userID})
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err == nil && n == 0 {
		return org.ErrNotMember
	}
	return err
}

func (r *OrgRepository) Members(ctx context.Context, orgID, after uuid.UUID, limit int) ([]org.Member, error) {
	pos, err := r.db.List[memberPO](ctx, `
		SELECT user_id, roles, joined_at FROM organization_members
		WHERE organization_id = @org AND user_id > @after ORDER BY user_id LIMIT @limit`,
		cask.Args{"org": orgID, "after": after, "limit": limit})
	if err != nil {
		return nil, err
	}
	found := make([]org.Member, len(pos))
	for i, po := range pos {
		found[i] = po.toDomain()
	}
	return found, nil
}

func (r *OrgRepository) MemberRoles(ctx context.Context, orgID, userID uuid.UUID) ([]string, error) {
	po, err := r.db.Get[rolesPO](ctx, `SELECT roles FROM organization_members WHERE organization_id = @org AND user_id = @user`,
		cask.Args{"org": orgID, "user": userID})
	if errors.Is(err, cask.ErrNotFound) {
		return nil, org.ErrNotMember
	}
	if err != nil {
		return nil, err
	}
	return strings.Fields(po.Roles), nil
}

func (r *OrgRepository) OfUser(ctx context.Context, userID uuid.UUID) ([]org.Membership, error) {
	pos, err := r.db.List[membershipPO](ctx, `
		SELECT o.id, o.pool_id, o.name, o.created_at, m.roles
		FROM organization_members m JOIN organizations o ON o.id = m.organization_id
		WHERE m.user_id = @user ORDER BY o.id`, cask.Args{"user": userID})
	if err != nil {
		return nil, err
	}
	found := make([]org.Membership, len(pos))
	for i, po := range pos {
		found[i] = org.Membership{Organization: org.Restore(po.ID, po.PoolID, po.Name, po.CreatedAt), Roles: strings.Fields(po.Roles)}
	}
	return found, nil
}

func (r *OrgRepository) SetAppRoles(ctx context.Context, appID, userID uuid.UUID, roles []string) error {
	args := cask.Args{"app": appID, "user": userID, "roles": strings.Join(roles, " ")}
	if len(roles) == 0 {
		_, err := r.db.Exec(ctx, `DELETE FROM app_roles WHERE app_id = @app AND user_id = @user`, args)
		return err
	}
	_, err := r.db.Exec(ctx, `
		INSERT INTO app_roles (app_id, user_id, roles) VALUES (@app, @user, @roles)
		ON CONFLICT (app_id, user_id) DO UPDATE SET roles = excluded.roles`, args)
	return err
}

func (r *OrgRepository) AppRoles(ctx context.Context, appID, userID uuid.UUID) ([]string, error) {
	po, err := r.db.Get[rolesPO](ctx, `SELECT roles FROM app_roles WHERE app_id = @app AND user_id = @user`,
		cask.Args{"app": appID, "user": userID})
	if errors.Is(err, cask.ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return strings.Fields(po.Roles), nil
}

type userRolesPO struct {
	UserID uuid.UUID `db:"user_id"`
	Roles  string    `db:"roles"`
}

func (r *OrgRepository) UsersWithRoles(ctx context.Context, appID uuid.UUID, roles []string, after uuid.UUID, limit int) ([]org.UserRoles, error) {
	pos, err := r.db.List[userRolesPO](ctx, `
		SELECT r.user_id, r.roles FROM app_roles r JOIN users u ON u.id = r.user_id
		WHERE r.app_id = @app AND r.user_id > @after AND u.status = 'active'
		  AND string_to_array(r.roles, ' ') && string_to_array(@roles, ' ')
		ORDER BY r.user_id LIMIT @limit`,
		cask.Args{"app": appID, "roles": strings.Join(roles, " "), "after": after, "limit": limit})
	if err != nil {
		return nil, err
	}
	found := make([]org.UserRoles, len(pos))
	for i, po := range pos {
		found[i] = org.UserRoles{UserID: po.UserID, Roles: strings.Fields(po.Roles)}
	}
	return found, nil
}

// LockAppRoles locks the app's row, but leaves rows that refer to the app,
// such as sessions, free to be added.
func (r *OrgRepository) LockAppRoles(ctx context.Context, appID uuid.UUID) (map[uuid.UUID][]string, error) {
	args := cask.Args{"app": appID}
	if _, err := r.db.Exec(ctx, `SELECT 1 FROM apps WHERE id = @app FOR NO KEY UPDATE`, args); err != nil {
		return nil, err
	}
	pos, err := r.db.List[userRolesPO](ctx, `
		SELECT r.user_id, r.roles FROM app_roles r JOIN users u ON u.id = r.user_id
		WHERE r.app_id = @app AND u.status = 'active'`, args)
	if err != nil {
		return nil, err
	}
	roles := make(map[uuid.UUID][]string, len(pos))
	for _, po := range pos {
		roles[po.UserID] = strings.Fields(po.Roles)
	}
	return roles, nil
}
