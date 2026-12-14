// Package persistence stores the domain in PostgreSQL through cask. Each
// file maps one entity: its persistent object (xxxPO) and repositories.
package persistence

import (
	"context"
	"errors"
	"time"
	"uuid"

	"github.com/luminyra/cask"
	"github.com/luminyra/ward/internal/domain/user"
)

type userPO struct {
	ID              uuid.UUID  `db:"id,pk"`
	AppID           uuid.UUID  `db:"app_id"`
	Email           string     `db:"email"`
	DisplayName     string     `db:"display_name"`
	PasswordHash    string     `db:"password_hash"`
	Status          string     `db:"status"`
	EmailVerifiedAt *time.Time `db:"email_verified_at"`
	CreatedAt       time.Time  `db:"created_at"`
	UpdatedAt       time.Time  `db:"updated_at,updated"`
	Version         int64      `db:"version,version"`
}

func newUserPO(u *user.User) userPO {
	return userPO{
		ID: u.ID(), AppID: u.AppID(), Email: u.Email().String(), DisplayName: u.DisplayName(),
		PasswordHash: u.PasswordHash(), Status: string(u.Status()), EmailVerifiedAt: u.EmailVerifiedAt(),
		CreatedAt: u.CreatedAt(),
	}
}

func (po userPO) toDomain() *user.User {
	return user.Restore(po.ID, po.AppID, user.RestoreEmail(po.Email), po.DisplayName, po.PasswordHash,
		user.Status(po.Status), po.EmailVerifiedAt, po.CreatedAt)
}

// UserRepository implements user.Repository.
type UserRepository struct {
	db    *cask.DB
	users *cask.Table[userPO]
}

// NewUserRepository keeps users in db.
func NewUserRepository(db *cask.DB) *UserRepository {
	return &UserRepository{db: db, users: db.Table[userPO]("users")}
}

// Add maps the unique index on (app_id, lower(email)) to
// user.ErrEmailTaken.
func (r *UserRepository) Add(ctx context.Context, u *user.User) error {
	po := newUserPO(u)
	err := r.users.Insert(ctx, &po)
	if errors.Is(err, cask.ErrConflict) {
		return user.ErrEmailTaken
	}
	return err
}

func (r *UserRepository) Get(ctx context.Context, id uuid.UUID) (*user.User, error) {
	po, err := r.users.First(ctx, cask.Args{"id": id})
	if errors.Is(err, cask.ErrNotFound) {
		return nil, user.ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return po.toDomain(), nil
}

func (r *UserRepository) FindByEmail(ctx context.Context, appID uuid.UUID, email user.Email) (*user.User, error) {
	po, err := r.db.Get[userPO](ctx, `
		SELECT * FROM users WHERE app_id = @app_id AND lower(email) = lower(@email)`,
		cask.Args{"app_id": appID, "email": email.String()})
	if errors.Is(err, cask.ErrNotFound) {
		return nil, user.ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return po.toDomain(), nil
}

func (r *UserRepository) Lock(ctx context.Context, id uuid.UUID) (*user.User, error) {
	po, err := r.lock(ctx, id)
	if errors.Is(err, cask.ErrNotFound) {
		return nil, user.ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return po.toDomain(), nil
}

// lock reads the user's row and holds it against other changes. It leaves
// rows that refer to the user free to be added, such as the event of a
// sign-out, which would otherwise wait while its session is being ended.
func (r *UserRepository) lock(ctx context.Context, id uuid.UUID) (userPO, error) {
	return r.db.Get[userPO](ctx, `SELECT * FROM users WHERE id = @id FOR NO KEY UPDATE`, cask.Args{"id": id})
}

// Update locks the user row, so concurrent updates apply one after another.
func (r *UserRepository) Update(ctx context.Context, id uuid.UUID, fn func(*user.User) error) error {
	return r.db.Tx(ctx, func(ctx context.Context) error {
		po, err := r.lock(ctx, id)
		if errors.Is(err, cask.ErrNotFound) {
			return user.ErrNotFound
		}
		if err != nil {
			return err
		}
		u := po.toDomain()
		if err := fn(u); err != nil {
			return err
		}
		next := newUserPO(u)
		next.UpdatedAt, next.Version = po.UpdatedAt, po.Version
		err = r.users.Update(ctx, &next, &next.Email, &next.DisplayName, &next.PasswordHash, &next.Status, &next.EmailVerifiedAt)
		if errors.Is(err, cask.ErrConflict) {
			return user.ErrEmailTaken
		}
		return err
	})
}

func (r *UserRepository) List(ctx context.Context, appID uuid.UUID, page user.Page) ([]*user.User, error) {
	pos, err := r.db.List[userPO](ctx, `
		SELECT * FROM users
		WHERE app_id = @app_id AND id > @after AND (@email = '' OR lower(email) = lower(@email))
		ORDER BY id LIMIT @limit`,
		cask.Args{"app_id": appID, "after": page.After, "email": page.Email, "limit": page.Limit})
	if err != nil {
		return nil, err
	}
	users := make([]*user.User, len(pos))
	for i, po := range pos {
		users[i] = po.toDomain()
	}
	return users, nil
}

func (r *UserRepository) Delete(ctx context.Context, id uuid.UUID) error {
	err := r.users.Delete(ctx, id)
	if errors.Is(err, cask.ErrNotFound) {
		return user.ErrNotFound
	}
	return err
}
