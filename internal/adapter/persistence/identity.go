package persistence

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"time"
	"uuid"

	"github.com/luminyra/cask"
	"github.com/luminyra/ward/internal/domain/identity"
)

type identityPO struct {
	ID        uuid.UUID `db:"id,pk"`
	UserID    uuid.UUID `db:"user_id"`
	PoolID    uuid.UUID `db:"pool_id"`
	Provider  string    `db:"provider"`
	Issuer    string    `db:"issuer"`
	Subject   string    `db:"subject"`
	Email     string    `db:"email"`
	CreatedAt time.Time `db:"created_at"`
}

func (po identityPO) toDomain(openIDs []openIDPO) *identity.Identity {
	i := &identity.Identity{
		ID: po.ID, UserID: po.UserID, PoolID: po.PoolID, Provider: po.Provider, Issuer: po.Issuer, Subject: po.Subject,
		Email: po.Email, CreatedAt: po.CreatedAt,
	}
	for _, o := range openIDs {
		if o.IdentityID != po.ID {
			continue
		}
		if i.OpenIDs == nil {
			i.OpenIDs = map[string]string{}
		}
		i.OpenIDs[o.AppID] = o.OpenID
	}
	return i
}

// openIDPO is the openid of a WeChat user in one WeChat app.
type openIDPO struct {
	IdentityID uuid.UUID `db:"identity_id,pk"`
	PoolID     uuid.UUID `db:"pool_id"`
	AppID      string    `db:"app_id,pk"`
	OpenID     string    `db:"openid"`
}

// IdentityRepository implements identity.Repository.
type IdentityRepository struct {
	db         *cask.DB
	identities *cask.Table[identityPO]
	openIDs    *cask.Table[openIDPO]
}

// NewIdentityRepository keeps identities in db.
func NewIdentityRepository(db *cask.DB) *IdentityRepository {
	return &IdentityRepository{
		db: db, identities: db.Table[identityPO]("identities"), openIDs: db.Table[openIDPO]("identity_openids"),
	}
}

func (r *IdentityRepository) Add(ctx context.Context, i *identity.Identity) error {
	err := r.db.Tx(ctx, func(ctx context.Context) error {
		err := r.identities.Insert(ctx, &identityPO{
			ID: i.ID, UserID: i.UserID, PoolID: i.PoolID, Provider: i.Provider, Issuer: i.Issuer, Subject: i.Subject,
			Email: i.Email, CreatedAt: i.CreatedAt,
		})
		if err != nil {
			return err
		}
		for _, app := range slices.Sorted(maps.Keys(i.OpenIDs)) {
			if err := r.openIDs.Insert(ctx, &openIDPO{IdentityID: i.ID, PoolID: i.PoolID, AppID: app, OpenID: i.OpenIDs[app]}); err != nil {
				return err
			}
		}
		return nil
	})
	if errors.Is(err, cask.ErrConflict) {
		return identity.ErrTaken
	}
	return err
}

func (r *IdentityRepository) Find(ctx context.Context, poolID uuid.UUID, issuer, subject string) (*identity.Identity, error) {
	po, err := r.identities.First(ctx, cask.Args{"pool_id": poolID, "issuer": issuer, "subject": subject})
	if errors.Is(err, cask.ErrNotFound) {
		return nil, identity.ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return r.load(ctx, po)
}

func (r *IdentityRepository) FindByOpenID(ctx context.Context, poolID uuid.UUID, appID, openID string) (*identity.Identity, error) {
	o, err := r.openIDs.First(ctx, cask.Args{"pool_id": poolID, "app_id": appID, "openid": openID})
	if errors.Is(err, cask.ErrNotFound) {
		return nil, identity.ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	po, err := r.identities.First(ctx, cask.Args{"id": o.IdentityID})
	if errors.Is(err, cask.ErrNotFound) {
		return nil, identity.ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return r.load(ctx, po)
}

func (r *IdentityRepository) SetOpenID(ctx context.Context, i *identity.Identity, appID, openID string) error {
	err := r.openIDs.Upsert(ctx, &openIDPO{IdentityID: i.ID, PoolID: i.PoolID, AppID: appID, OpenID: openID},
		cask.OnConflict("identity_id", "app_id"), cask.Set("openid"))
	if errors.Is(err, cask.ErrConflict) {
		return identity.ErrTaken
	}
	return err
}

func (r *IdentityRepository) SetSubject(ctx context.Context, i *identity.Identity, subject string) error {
	res, err := r.db.Exec(ctx, `UPDATE identities SET subject = @subject WHERE id = @id`, cask.Args{"subject": subject, "id": i.ID})
	if errors.Is(err, cask.ErrConflict) {
		return identity.ErrTaken
	}
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil || n == 0 {
		return cmp.Or(err, identity.ErrNotFound)
	}
	return nil
}

// load completes an identity with its openids.
func (r *IdentityRepository) load(ctx context.Context, po identityPO) (*identity.Identity, error) {
	openIDs, err := r.openIDs.Find(ctx, cask.Args{"identity_id": po.ID})
	if err != nil {
		return nil, err
	}
	return po.toDomain(openIDs), nil
}

func (r *IdentityRepository) OfUser(ctx context.Context, userID uuid.UUID) ([]*identity.Identity, error) {
	pos, err := r.identities.Find(ctx, cask.Args{"user_id": userID}, cask.Order("created_at,id", "created_at", "id"))
	if err != nil || len(pos) == 0 {
		return nil, err
	}
	ids := make([]uuid.UUID, len(pos))
	for i, po := range pos {
		ids[i] = po.ID
	}
	openIDs, err := r.db.List[openIDPO](ctx, `SELECT * FROM identity_openids WHERE identity_id IN (@ids)`, cask.Args{"ids": ids})
	if err != nil {
		return nil, err
	}
	found := make([]*identity.Identity, len(pos))
	for i, po := range pos {
		found[i] = po.toDomain(openIDs)
	}
	return found, nil
}

func (r *IdentityRepository) Delete(ctx context.Context, userID, id uuid.UUID) error {
	n, err := r.identities.DeleteWhere(ctx, cask.Args{"id": id, "user_id": userID})
	if err != nil {
		return err
	}
	if n == 0 {
		return identity.ErrNotFound
	}
	return nil
}

func (r *IdentityRepository) DeleteAllOfUser(ctx context.Context, userID uuid.UUID) (int64, error) {
	return r.identities.DeleteWhere(ctx, cask.Args{"user_id": userID})
}

type flowPO struct {
	Digest   []byte    `db:"digest,pk"`
	AppID    uuid.UUID `db:"app_id"`
	Provider string    `db:"provider"`
	Query    string    `db:"query"`
	Nonce    string    `db:"nonce"`
	Verifier string    `db:"verifier"`
	Variant  string    `db:"variant"`
	// LinkTo and External are null when unset.
	LinkTo    *uuid.UUID `db:"link_to"`
	External  *string    `db:"external"`
	ExpiresAt time.Time  `db:"expires_at"`
}

const flowColumns = `digest, app_id, provider, query, nonce, verifier, variant, link_to, external, expires_at`

func (po flowPO) toDomain() (*identity.Flow, error) {
	f := &identity.Flow{
		AppID: po.AppID, Provider: po.Provider, Query: po.Query, Nonce: po.Nonce, Verifier: po.Verifier, Variant: po.Variant,
		ExpiresAt: po.ExpiresAt,
	}
	copy(f.Digest[:], po.Digest)
	if po.LinkTo != nil {
		f.LinkTo = *po.LinkTo
	}
	if po.External != nil {
		f.External = &identity.External{}
		if err := json.Unmarshal([]byte(*po.External), f.External); err != nil {
			return nil, err
		}
	}
	return f, nil
}

// FlowRepository implements identity.FlowRepository.
type FlowRepository struct {
	db    *cask.DB
	flows *cask.Table[flowPO]
}

// NewFlowRepository keeps the sign-ins with providers that are under way in
// db.
func NewFlowRepository(db *cask.DB) *FlowRepository {
	return &FlowRepository{db: db, flows: db.Table[flowPO]("identity_flows")}
}

func (r *FlowRepository) Add(ctx context.Context, f *identity.Flow) error {
	po := &flowPO{
		Digest: f.Digest[:], AppID: f.AppID, Provider: f.Provider, Query: f.Query, Nonce: f.Nonce, Verifier: f.Verifier,
		Variant: f.Variant, ExpiresAt: f.ExpiresAt,
	}
	if f.LinkTo != (uuid.UUID{}) {
		po.LinkTo = &f.LinkTo
	}
	if f.External != nil {
		encoded, err := json.Marshal(f.External)
		if err != nil {
			return err
		}
		po.External = new(string(encoded))
	}
	return r.flows.Insert(ctx, po)
}

func (r *FlowRepository) Get(ctx context.Context, digest [sha256.Size]byte) (*identity.Flow, error) {
	return r.read(ctx, `SELECT `+flowColumns+` FROM identity_flows WHERE digest = @digest`, digest)
}

func (r *FlowRepository) Take(ctx context.Context, digest [sha256.Size]byte) (*identity.Flow, error) {
	return r.read(ctx, `DELETE FROM identity_flows WHERE digest = @digest RETURNING `+flowColumns, digest)
}

func (r *FlowRepository) read(ctx context.Context, query string, digest [sha256.Size]byte) (*identity.Flow, error) {
	po, err := r.db.Get[flowPO](ctx, query, cask.Args{"digest": digest[:]})
	if errors.Is(err, cask.ErrNotFound) {
		return nil, identity.ErrNoFlow
	}
	if err != nil {
		return nil, err
	}
	return po.toDomain()
}

// DeleteExpired removes the sign-ins nothing finished in time.
func (r *FlowRepository) DeleteExpired(ctx context.Context, now time.Time) (int64, error) {
	res, err := r.db.Exec(ctx, `DELETE FROM identity_flows WHERE expires_at <= @now`, cask.Args{"now": now})
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}
