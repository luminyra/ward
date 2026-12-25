package persistence

import (
	"context"
	"time"
	"uuid"

	"github.com/luminyra/cask"
	"github.com/luminyra/ward/internal/domain/activity"
	"github.com/luminyra/ward/internal/domain/app"
)

type appEventPO struct {
	ID        uuid.UUID     `db:"id,pk"`
	AppID     uuid.UUID     `db:"app_id"`
	Kind      app.EventKind `db:"kind"`
	UserID    *uuid.UUID    `db:"user_id"`
	At        time.Time     `db:"at"`
	IP        string        `db:"ip"`
	UserAgent string        `db:"user_agent"`
	KeyHint   string        `db:"key_hint"`
}

// AppEventRepository implements app.EventRepository.
type AppEventRepository struct {
	db     *cask.DB
	events *cask.Table[appEventPO]
}

// NewAppEventRepository keeps what operators did to apps in db.
func NewAppEventRepository(db *cask.DB) *AppEventRepository {
	return &AppEventRepository{db: db, events: db.Table[appEventPO]("app_events")}
}

func (r *AppEventRepository) Add(ctx context.Context, e *app.Event) error {
	po := &appEventPO{ID: e.ID, AppID: e.AppID, Kind: e.Kind, At: e.At, IP: e.Client.IP, UserAgent: e.Client.UserAgent, KeyHint: e.KeyHint}
	if e.UserID != (uuid.UUID{}) {
		po.UserID = &e.UserID
	}
	return r.events.Insert(ctx, po)
}

func (r *AppEventRepository) ListOfApp(ctx context.Context, appID uuid.UUID, page activity.Page) ([]*app.Event, error) {
	pos, err := r.db.List[appEventPO](ctx, `
		SELECT * FROM app_events
		WHERE app_id = @app_id AND (@all OR id < @before)
		ORDER BY id DESC LIMIT @limit`,
		cask.Args{"app_id": appID, "all": page.Before == uuid.UUID{}, "before": page.Before, "limit": page.Limit})
	if err != nil {
		return nil, err
	}
	events := make([]*app.Event, len(pos))
	for i, po := range pos {
		events[i] = &app.Event{
			ID: po.ID, AppID: po.AppID, Kind: po.Kind, At: po.At, KeyHint: po.KeyHint,
			Client: activity.Client{IP: po.IP, UserAgent: po.UserAgent},
		}
		if po.UserID != nil {
			events[i].UserID = *po.UserID
		}
	}
	return events, nil
}

func (r *AppEventRepository) DeleteBefore(ctx context.Context, t time.Time) (int64, error) {
	res, err := r.db.Exec(ctx, `DELETE FROM app_events WHERE at < @t`, cask.Args{"t": t})
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}
