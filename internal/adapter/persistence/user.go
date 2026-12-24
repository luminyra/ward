// Package persistence stores the domain in PostgreSQL through cask. Each
// file maps one entity: its persistent object (xxxPO) and repositories.
package persistence

import (
	"context"
	"errors"
	"slices"
	"time"
	"uuid"

	"github.com/luminyra/cask"
	"github.com/luminyra/ward/internal/domain/user"
)

type userPO struct {
	ID           uuid.UUID `db:"id,pk"`
	PoolID       uuid.UUID `db:"pool_id"`
	DisplayName  string    `db:"display_name"`
	Picture      string    `db:"picture"`
	PasswordHash string    `db:"password_hash"`
	Temporary    bool      `db:"password_temporary"`
	Status       string    `db:"status"`
	CreatedAt    time.Time `db:"created_at"`
	UpdatedAt    time.Time `db:"updated_at,updated"`
	Version      int64     `db:"version,version"`
}

type identifierPO struct {
	UserID     uuid.UUID  `db:"user_id,pk"`
	Kind       string     `db:"kind,pk"`
	PoolID     uuid.UUID  `db:"pool_id"`
	Value      string     `db:"value"`
	Key        string     `db:"key"`
	VerifiedAt *time.Time `db:"verified_at"`
}

func newUserPO(u *user.User) userPO {
	return userPO{
		ID: u.ID(), PoolID: u.PoolID(), DisplayName: u.DisplayName(), Picture: string(u.Picture()),
		PasswordHash: u.PasswordHash(), Temporary: u.PasswordTemporary(), Status: string(u.Status()), CreatedAt: u.CreatedAt(),
	}
}

func (po userPO) toDomain(identifiers []identifierPO) *user.User {
	claims := make([]user.Claim, len(identifiers))
	for i, id := range identifiers {
		claims[i] = user.Claim{Identifier: user.RestoreIdentifier(user.Kind(id.Kind), id.Value), VerifiedAt: id.VerifiedAt}
	}
	u := user.Restore(po.ID, po.PoolID, claims, po.DisplayName, po.PasswordHash, user.Status(po.Status), po.CreatedAt)
	u.SetPicture(user.Picture(po.Picture))
	if po.Temporary {
		u.MakePasswordTemporary()
	}
	return u
}

// taken is the error of a user given an identifier of the kind that another
// user of the pool has.
var taken = map[user.Kind]error{
	user.EmailKind: user.ErrEmailTaken, user.UsernameKind: user.ErrUsernameTaken, user.PhoneKind: user.ErrPhoneTaken,
}

// UserRepository implements user.Repository.
type UserRepository struct {
	db          *cask.DB
	users       *cask.Table[userPO]
	identifiers *cask.Table[identifierPO]
}

// NewUserRepository keeps users in db.
func NewUserRepository(db *cask.DB) *UserRepository {
	return &UserRepository{db: db, users: db.Table[userPO]("users"), identifiers: db.Table[identifierPO]("identifiers")}
}

// Add maps the unique index on an identifier's pool, kind and key to the
// error of its kind.
func (r *UserRepository) Add(ctx context.Context, u *user.User) error {
	return r.db.Tx(ctx, func(ctx context.Context) error {
		po := newUserPO(u)
		if err := r.users.Insert(ctx, &po); err != nil {
			return err
		}
		return r.claim(ctx, u, u.Claims())
	})
}

// claim stores identifiers of u, which has none of their kinds stored.
func (r *UserRepository) claim(ctx context.Context, u *user.User, claims []user.Claim) error {
	for _, c := range claims {
		err := r.identifiers.Insert(ctx, &identifierPO{
			UserID: u.ID(), Kind: string(c.Kind()), PoolID: u.PoolID(), Value: c.String(), Key: c.Key(), VerifiedAt: c.VerifiedAt,
		})
		if errors.Is(err, cask.ErrConflict) {
			return taken[c.Kind()]
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// load completes a row, read by row, with the user's identifiers.
func (r *UserRepository) load(ctx context.Context, po userPO, err error) (*user.User, error) {
	if errors.Is(err, cask.ErrNotFound) {
		return nil, user.ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	identifiers, err := r.identifiers.Find(ctx, cask.Args{"user_id": po.ID})
	if err != nil {
		return nil, err
	}
	return po.toDomain(identifiers), nil
}

func (r *UserRepository) Get(ctx context.Context, id uuid.UUID) (*user.User, error) {
	po, err := r.users.First(ctx, cask.Args{"id": id})
	return r.load(ctx, po, err)
}

// byIdentifier selects the users with the identifier of @kind and @key in
// @pool.
const byIdentifier = `SELECT user_id FROM identifiers WHERE pool_id = @pool AND kind = @kind AND key = @key`

func (r *UserRepository) Find(ctx context.Context, poolID uuid.UUID, id user.Identifier) (*user.User, error) {
	po, err := r.db.Get[userPO](ctx, `SELECT * FROM users WHERE id IN (`+byIdentifier+`)`,
		cask.Args{"pool": poolID, "kind": string(id.Kind()), "key": id.Key()})
	return r.load(ctx, po, err)
}

func (r *UserRepository) Lock(ctx context.Context, id uuid.UUID) (*user.User, error) {
	po, err := r.lock(ctx, id)
	return r.load(ctx, po, err)
}

// lock reads the user's row and holds it against other changes, to their
// identifiers too. It leaves rows that refer to the user free to be added,
// such as the event of a sign-out, which would otherwise wait while its
// session is being ended.
func (r *UserRepository) lock(ctx context.Context, id uuid.UUID) (userPO, error) {
	return r.db.Get[userPO](ctx, `SELECT * FROM users WHERE id = @id FOR NO KEY UPDATE`, cask.Args{"id": id})
}

// Update locks the user row, so concurrent updates apply one after another.
func (r *UserRepository) Update(ctx context.Context, id uuid.UUID, fn func(*user.User) error) error {
	return r.db.Tx(ctx, func(ctx context.Context) error {
		po, err := r.lock(ctx, id)
		u, err := r.load(ctx, po, err)
		if err != nil {
			return err
		}
		before := u.Claims()
		if err := fn(u); err != nil {
			return err
		}
		next := newUserPO(u)
		next.UpdatedAt, next.Version = po.UpdatedAt, po.Version
		if err := r.users.Update(ctx, &next, &next.DisplayName, &next.Picture, &next.PasswordHash, &next.Temporary, &next.Status); err != nil {
			return err
		}
		return r.reclaim(ctx, u, before)
	})
}

// reclaim stores how the identifiers of u differ from those it had.
func (r *UserRepository) reclaim(ctx context.Context, u *user.User, before []user.Claim) error {
	var changed []user.Claim
	for _, c := range u.Claims() {
		if slices.ContainsFunc(before, func(b user.Claim) bool {
			if b.Identifier != c.Identifier {
				return false
			}
			if b.VerifiedAt == nil || c.VerifiedAt == nil {
				return b.VerifiedAt == nil && c.VerifiedAt == nil
			}
			return b.VerifiedAt.Equal(*c.VerifiedAt)
		}) {
			continue
		}
		if _, err := r.identifiers.DeleteWhere(ctx, cask.Args{"user_id": u.ID(), "kind": string(c.Kind())}); err != nil {
			return err
		}
		changed = append(changed, c)
	}
	return r.claim(ctx, u, changed)
}

func (r *UserRepository) List(ctx context.Context, poolID uuid.UUID, page user.Page) ([]*user.User, error) {
	pos, err := r.db.List[userPO](ctx, `
		SELECT * FROM users
		WHERE pool_id = @pool AND id > @after AND (@kind = '' OR id IN (`+byIdentifier+`))
		ORDER BY id LIMIT @limit`,
		cask.Args{"pool": poolID, "after": page.After, "kind": string(page.Identifier.Kind()), "key": page.Identifier.Key(), "limit": page.Limit})
	if err != nil || len(pos) == 0 {
		return nil, err
	}
	ids := make([]uuid.UUID, len(pos))
	for i, po := range pos {
		ids[i] = po.ID
	}
	identifiers, err := r.db.List[identifierPO](ctx, `SELECT * FROM identifiers WHERE user_id IN (@ids)`, cask.Args{"ids": ids})
	if err != nil {
		return nil, err
	}
	byUser := map[uuid.UUID][]identifierPO{}
	for _, id := range identifiers {
		byUser[id.UserID] = append(byUser[id.UserID], id)
	}
	users := make([]*user.User, len(pos))
	for i, po := range pos {
		users[i] = po.toDomain(byUser[po.ID])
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
