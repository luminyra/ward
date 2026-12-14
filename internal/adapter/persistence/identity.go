package persistence

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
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

func (po identityPO) toDomain() *identity.Identity {
	return &identity.Identity{
		ID: po.ID, UserID: po.UserID, PoolID: po.PoolID, Provider: po.Provider, Issuer: po.Issuer, Subject: po.Subject,
		Email: po.Email, CreatedAt: po.CreatedAt,
	}
}

// IdentityRepository implements identity.Repository.
type IdentityRepository struct{ identities *cask.Table[identityPO] }

// NewIdentityRepository keeps identities in db.
func NewIdentityRepository(db *cask.DB) *IdentityRepository {
	return &IdentityRepository{identities: db.Table[identityPO]("identities")}
}

func (r *IdentityRepository) Add(ctx context.Context, i *identity.Identity) error {
	err := r.identities.Insert(ctx, &identityPO{
		ID: i.ID, UserID: i.UserID, PoolID: i.PoolID, Provider: i.Provider, Issuer: i.Issuer, Subject: i.Subject,
		Email: i.Email, CreatedAt: i.CreatedAt,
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
	return po.toDomain(), nil
}

func (r *IdentityRepository) OfUser(ctx context.Context, userID uuid.UUID) ([]*identity.Identity, error) {
	pos, err := r.identities.Find(ctx, cask.Args{"user_id": userID}, cask.Order("created_at,id", "created_at", "id"))
	if err != nil {
		return nil, err
	}
	found := make([]*identity.Identity, len(pos))
	for i, po := range pos {
		found[i] = po.toDomain()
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
	// LinkTo and External are null when unset.
	LinkTo    *uuid.UUID `db:"link_to"`
	External  *string    `db:"external"`
	ExpiresAt time.Time  `db:"expires_at"`
}

const flowColumns = `digest, app_id, provider, query, nonce, verifier, link_to, external, expires_at`

func (po flowPO) toDomain() (*identity.Flow, error) {
	f := &identity.Flow{
		AppID: po.AppID, Provider: po.Provider, Query: po.Query, Nonce: po.Nonce, Verifier: po.Verifier, ExpiresAt: po.ExpiresAt,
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
		ExpiresAt: f.ExpiresAt,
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
