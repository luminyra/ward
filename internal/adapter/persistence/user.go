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
	// UsernameChosenAt is when the user last chose their username.
	UsernameChosenAt *time.Time `db:"username_chosen_at"`
	Status           string     `db:"status"`
	DisabledReason   string     `db:"disabled_reason"`
	DisabledUntil    *time.Time `db:"disabled_until"`
	CreatedAt        time.Time  `db:"created_at"`
	UpdatedAt        time.Time  `db:"updated_at,updated"`
	Version          int64      `db:"version,version"`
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
	po := userPO{
		ID: u.ID(), PoolID: u.PoolID(), DisplayName: u.DisplayName(), Picture: string(u.Picture()),
		PasswordHash: u.PasswordHash(), Temporary: u.PasswordTemporary(), UsernameChosenAt: u.UsernameChosenAt(), Status: string(u.Status()), CreatedAt: u.CreatedAt(),
		DisabledReason: u.Disabling().Reason,
	}
	if until := u.Disabling().Until; !until.IsZero() {
		po.DisabledUntil = &until
	}
	return po
}

func (po userPO) toDomain(identifiers []identifierPO) *user.User {
	claims := make([]user.Claim, len(identifiers))
	for i, id := range identifiers {
		claims[i] = user.Claim{Identifier: user.RestoreIdentifier(user.Kind(id.Kind), id.Value), VerifiedAt: id.VerifiedAt}
	}
	u := user.Restore(po.ID, po.PoolID, claims, po.DisplayName, po.PasswordHash, user.Status(po.Status), po.CreatedAt)
	u.SetPicture(user.Picture(po.Picture))
	u.RestoreUsernameChosenAt(po.UsernameChosenAt)
	if u.Status() == user.Disabled {
		d := user.Disabling{Reason: po.DisabledReason}
		if po.DisabledUntil != nil {
			d.Until = po.DisabledUntil.UTC()
		}
		u.Disable(d)
	}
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
		if err == nil && c.Kind() == user.UsernameKind {
			err = r.unhold(ctx, u, c.Key())
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// holdOf is how long the usernames of the pool @pool are held.
const holdOf = `(SELECT coalesce(max(username_hold), 0) FROM apps WHERE pool_id = @pool)`

// hold keeps the username of the user, unless its key is the one they stay
// with, from others for as long as their pool holds usernames.
func (r *UserRepository) hold(ctx context.Context, u *user.User, stay string) error {
	_, err := r.db.Exec(ctx, `
		INSERT INTO username_holds (pool_id, key, user_id, left_at)
		SELECT pool_id, key, user_id, now() FROM identifiers
		WHERE user_id = @user AND kind = @kind AND key <> @stay AND `+holdOf+` > 0
		ON CONFLICT (pool_id, key) DO UPDATE SET user_id = excluded.user_id, left_at = excluded.left_at`,
		cask.Args{"user": u.ID(), "pool": u.PoolID(), "kind": string(user.UsernameKind), "stay": stay})
	return err
}

// unhold ends the hold on a username that u was just given, or reports
// user.ErrUsernameTaken if it is held for someone else. It comes after the
// insert into identifiers, which waits for whoever is leaving the username at
// this moment: only then is their hold there to be seen.
func (r *UserRepository) unhold(ctx context.Context, u *user.User, key string) error {
	args := cask.Args{"pool": u.PoolID(), "key": key, "user": u.ID()}
	if _, err := r.db.Exec(ctx, `
		DELETE FROM username_holds
		WHERE pool_id = @pool AND key = @key AND (user_id = @user OR left_at + `+holdOf+` * interval '1 second' <= now())`, args); err != nil {
		return err
	}
	held, err := r.db.List[holdPO](ctx, `SELECT key FROM username_holds WHERE pool_id = @pool AND key = @key`, args)
	if err != nil {
		return err
	}
	if len(held) != 0 {
		return user.ErrUsernameTaken
	}
	return nil
}

type holdPO struct {
	Key string `db:"key"`
}

// DeleteExpiredHolds forgets who left the usernames that are free again, and
// returns how many there were.
func (r *UserRepository) DeleteExpiredHolds(ctx context.Context) (int64, error) {
	res, err := r.db.Exec(ctx, `
		DELETE FROM username_holds h
		WHERE left_at + (SELECT coalesce(max(username_hold), 0) FROM apps WHERE pool_id = h.pool_id) * interval '1 second' <= now()`)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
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
		if err := r.users.Update(ctx, &next, &next.DisplayName, &next.Picture, &next.PasswordHash, &next.Temporary, &next.UsernameChosenAt, &next.Status, &next.DisabledReason, &next.DisabledUntil); err != nil {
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
		if c.Kind() == user.UsernameKind {
			if err := r.hold(ctx, u, c.Key()); err != nil {
				return err
			}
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
	if err != nil {
		return nil, err
	}
	return r.loadAll(ctx, pos)
}

// ByID returns the users with the IDs, without those there are none of.
func (r *UserRepository) ByID(ctx context.Context, ids []uuid.UUID) (map[uuid.UUID]*user.User, error) {
	found := map[uuid.UUID]*user.User{}
	if len(ids) == 0 {
		return found, nil
	}
	pos, err := r.db.List[userPO](ctx, `SELECT * FROM users WHERE id IN (@ids)`, cask.Args{"ids": ids})
	if err != nil {
		return nil, err
	}
	users, err := r.loadAll(ctx, pos)
	for _, u := range users {
		found[u.ID()] = u
	}
	return found, err
}

// DueToBeEnabled returns up to limit disabled users whose time is over at
// now, those longest over first.
func (r *UserRepository) DueToBeEnabled(ctx context.Context, now time.Time, limit int) ([]uuid.UUID, error) {
	pos, err := r.db.List[userPO](ctx, `SELECT * FROM users WHERE disabled_until <= @now ORDER BY disabled_until LIMIT @limit`,
		cask.Args{"now": now, "limit": limit})
	ids := make([]uuid.UUID, len(pos))
	for i, po := range pos {
		ids[i] = po.ID
	}
	return ids, err
}

// Unnamed is a user without a username, and an app of their pool.
type Unnamed struct {
	UserID uuid.UUID `db:"user_id"`
	AppID  uuid.UUID `db:"app_id"`
}

// ToBeNamed returns up to limit users without a username of the pools that give
// them.
func (r *UserRepository) ToBeNamed(ctx context.Context, limit int) ([]Unnamed, error) {
	return r.db.List[Unnamed](ctx, `
		SELECT u.id AS user_id, p.app_id FROM users u
		JOIN (SELECT DISTINCT ON (pool_id) pool_id, id AS app_id FROM apps WHERE given_username_prefix <> '' ORDER BY pool_id, id) p USING (pool_id)
		WHERE NOT EXISTS (SELECT 1 FROM identifiers i WHERE i.user_id = u.id AND i.kind = @kind)
		LIMIT @limit`,
		cask.Args{"kind": string(user.UsernameKind), "limit": limit})
}

// loadAll completes rows with the users' identifiers.
func (r *UserRepository) loadAll(ctx context.Context, pos []userPO) ([]*user.User, error) {
	if len(pos) == 0 {
		return nil, nil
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

// Delete removes the user, whose username is held as one they left.
func (r *UserRepository) Delete(ctx context.Context, id uuid.UUID) error {
	return r.db.Tx(ctx, func(ctx context.Context) error {
		u, err := r.Lock(ctx, id)
		if err != nil {
			return err
		}
		if err := r.hold(ctx, u, ""); err != nil {
			return err
		}
		return r.users.Delete(ctx, id)
	})
}
