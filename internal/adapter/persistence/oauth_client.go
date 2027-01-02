package persistence

import (
	"context"
	"errors"
	"strings"
	"time"
	"uuid"

	"github.com/luminyra/cask"
	"github.com/luminyra/ward/internal/domain/oauth"
)

type oauthClientPO struct {
	ID   uuid.UUID `db:"id,pk"`
	Name string    `db:"name"`
	// RedirectURIs is space-separated.
	RedirectURIs string    `db:"redirect_uris"`
	CreatedAt    time.Time `db:"created_at"`
	// UsedAt is null until a user allowed the client something.
	UsedAt *time.Time `db:"used_at"`
}

// ClientRepository implements oauth.ClientRepository.
type ClientRepository struct {
	db      *cask.DB
	clients *cask.Table[oauthClientPO]
}

// NewClientRepository keeps registered clients in db.
func NewClientRepository(db *cask.DB) *ClientRepository {
	return &ClientRepository{db: db, clients: db.Table[oauthClientPO]("oauth_clients")}
}

func (r *ClientRepository) Add(ctx context.Context, c *oauth.Client) error {
	return r.db.Tx(ctx, func(ctx context.Context) error {
		if err := r.clients.Insert(ctx, &oauthClientPO{
			ID: c.ID, Name: c.Name, RedirectURIs: strings.Join(c.RedirectURIs, " "), CreatedAt: c.CreatedAt,
		}); err != nil {
			return err
		}
		_, err := r.db.Exec(ctx, `
			DELETE FROM oauth_clients WHERE used_at IS NULL AND id IN (
				SELECT id FROM oauth_clients WHERE used_at IS NULL ORDER BY created_at DESC, id OFFSET @max)`,
			cask.Args{"max": oauth.MaxUnusedClients})
		return err
	})
}

func (r *ClientRepository) Get(ctx context.Context, id uuid.UUID) (*oauth.Client, error) {
	po, err := r.clients.First(ctx, cask.Args{"id": id})
	if errors.Is(err, cask.ErrNotFound) {
		return nil, oauth.ErrUnknownClient
	}
	if err != nil {
		return nil, err
	}
	return &oauth.Client{ID: po.ID, Name: po.Name, RedirectURIs: strings.Fields(po.RedirectURIs), CreatedAt: po.CreatedAt}, nil
}

func (r *ClientRepository) Use(ctx context.Context, id uuid.UUID, now time.Time) error {
	res, err := r.db.Exec(ctx, `UPDATE oauth_clients SET used_at = @now WHERE id = @id`, cask.Args{"id": id, "now": now})
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil || n != 0 {
		return err
	}
	return oauth.ErrUnknownClient
}

// DeleteExpired removes the registrations that were never used in time, and
// those not used for long that have no open session.
func (r *ClientRepository) DeleteExpired(ctx context.Context, now time.Time) (int64, error) {
	res, err := r.db.Exec(ctx, `
		DELETE FROM oauth_clients c WHERE used_at IS NULL AND created_at <= @unused
			OR used_at <= @used AND NOT EXISTS (SELECT 1 FROM sessions s WHERE s.client_id = c.id AND s.ended_at IS NULL)`,
		cask.Args{"unused": now.Add(-oauth.UnusedClientLifetime), "used": now.Add(-oauth.UsedClientLifetime)})
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}
