package persistence

import (
	"context"
	"errors"
	"strings"
	"time"
	"uuid"

	"github.com/luminyra/cask"
	"github.com/luminyra/ward/internal/domain/app"
)

type webhookPO struct {
	ID          uuid.UUID `db:"id,pk"`
	AppID       uuid.UUID `db:"app_id"`
	URL         string    `db:"url"`
	EventTypes  string    `db:"event_types"`
	Description string    `db:"description"`
	Disabled    bool      `db:"disabled"`
	Secret      string    `db:"secret"`
	// PreviousSecret signs until PreviousSecretExpiresAt, besides Secret.
	PreviousSecret          string     `db:"previous_secret"`
	PreviousSecretExpiresAt *time.Time `db:"previous_secret_expires_at"`
	CreatedAt               time.Time  `db:"created_at"`
	UpdatedAt               time.Time  `db:"updated_at"`
}

func newWebhookPO(w *app.Webhook) webhookPO {
	po := webhookPO{
		ID: w.ID(), AppID: w.AppID(), URL: w.URL(), EventTypes: strings.Join(w.EventTypes(), " "), Description: w.Description(),
		Disabled: w.Disabled(), Secret: w.Secret(), CreatedAt: w.CreatedAt(), UpdatedAt: w.UpdatedAt(),
	}
	if previous, until := w.PreviousSecret(); previous != "" {
		po.PreviousSecret, po.PreviousSecretExpiresAt = previous, &until
	}
	return po
}

func (po webhookPO) toDomain() *app.Webhook {
	var until time.Time
	if po.PreviousSecretExpiresAt != nil {
		until = *po.PreviousSecretExpiresAt
	}
	spec := app.WebhookSpec{URL: po.URL, EventTypes: strings.Fields(po.EventTypes), Description: po.Description}
	return app.RestoreWebhook(po.ID, po.AppID, spec, po.Disabled, po.Secret, po.PreviousSecret, until, po.CreatedAt, po.UpdatedAt)
}

// lockedApp is an app row locked while its webhooks are counted.
type lockedApp struct {
	ID uuid.UUID `db:"id"`
}

// WebhookRepository implements app.WebhookRepository.
type WebhookRepository struct {
	db       *cask.DB
	webhooks *cask.Table[webhookPO]
}

// NewWebhookRepository keeps webhooks in db.
func NewWebhookRepository(db *cask.DB) *WebhookRepository {
	return &WebhookRepository{db: db, webhooks: db.Table[webhookPO]("app_webhooks")}
}

// Add locks the app, so that two webhooks added at once cannot take it past
// app.MaxWebhooks.
func (r *WebhookRepository) Add(ctx context.Context, w *app.Webhook) error {
	return r.db.Tx(ctx, func(ctx context.Context) error {
		locked, err := r.db.List[lockedApp](ctx, `SELECT id FROM apps WHERE id = @id FOR UPDATE`, cask.Args{"id": w.AppID()})
		if err != nil {
			return err
		}
		if len(locked) == 0 {
			return app.ErrNotFound
		}
		count, err := r.webhooks.Count(ctx, cask.Args{"app_id": w.AppID()})
		if err != nil {
			return err
		}
		if count >= app.MaxWebhooks {
			return app.ErrTooManyWebhooks
		}
		po := newWebhookPO(w)
		return r.webhooks.Insert(ctx, &po)
	})
}

func (r *WebhookRepository) Get(ctx context.Context, appID, id uuid.UUID) (*app.Webhook, error) {
	po, err := r.webhooks.First(ctx, cask.Args{"id": id, "app_id": appID})
	if errors.Is(err, cask.ErrNotFound) {
		return nil, app.ErrWebhookNotFound
	}
	if err != nil {
		return nil, err
	}
	return po.toDomain(), nil
}

// ByID returns the webhook with the ID, whatever its app, or
// app.ErrWebhookNotFound.
func (r *WebhookRepository) ByID(ctx context.Context, id uuid.UUID) (*app.Webhook, error) {
	po, err := r.webhooks.Get(ctx, id)
	if errors.Is(err, cask.ErrNotFound) {
		return nil, app.ErrWebhookNotFound
	}
	if err != nil {
		return nil, err
	}
	return po.toDomain(), nil
}

func (r *WebhookRepository) List(ctx context.Context, appID uuid.UUID) ([]*app.Webhook, error) {
	pos, err := r.webhooks.Find(ctx, cask.Args{"app_id": appID}, cask.Order("id", "id"))
	if err != nil {
		return nil, err
	}
	out := make([]*app.Webhook, len(pos))
	for i, po := range pos {
		out[i] = po.toDomain()
	}
	return out, nil
}

// Update locks the webhook's row, so concurrent updates apply one after
// another.
func (r *WebhookRepository) Update(ctx context.Context, appID, id uuid.UUID, fn func(*app.Webhook) error) error {
	return r.db.Tx(ctx, func(ctx context.Context) error {
		po, err := r.webhooks.First(ctx, cask.Args{"id": id, "app_id": appID}, cask.ForUpdate())
		if errors.Is(err, cask.ErrNotFound) {
			return app.ErrWebhookNotFound
		}
		if err != nil {
			return err
		}
		w := po.toDomain()
		if err := fn(w); err != nil {
			return err
		}
		po = newWebhookPO(w)
		return r.webhooks.Update(ctx, &po)
	})
}

func (r *WebhookRepository) Delete(ctx context.Context, appID, id uuid.UUID) error {
	n, err := r.webhooks.DeleteWhere(ctx, cask.Args{"id": id, "app_id": appID})
	if err != nil {
		return err
	}
	if n == 0 {
		return app.ErrWebhookNotFound
	}
	return nil
}
