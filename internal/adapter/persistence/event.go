package persistence

import (
	"context"
	"time"
	"uuid"

	"github.com/luminyra/cask"
	"github.com/luminyra/ward/internal/domain/activity"
)

type eventPO struct {
	ID        uuid.UUID     `db:"id,pk"`
	UserID    uuid.UUID     `db:"user_id"`
	Kind      activity.Kind `db:"kind"`
	At        time.Time     `db:"at"`
	IP        string        `db:"ip"`
	UserAgent string        `db:"user_agent"`
}

// EventRepository implements activity.Repository.
type EventRepository struct {
	db     *cask.DB
	events *cask.Table[eventPO]
}

// NewEventRepository keeps users' events in db.
func NewEventRepository(db *cask.DB) *EventRepository {
	return &EventRepository{db: db, events: db.Table[eventPO]("user_events")}
}

func (r *EventRepository) Add(ctx context.Context, e *activity.Event) error {
	return r.events.Insert(ctx, &eventPO{
		ID: e.ID, UserID: e.UserID, Kind: e.Kind, At: e.At, IP: e.Client.IP, UserAgent: e.Client.UserAgent,
	})
}

func (r *EventRepository) ListOfUser(ctx context.Context, userID uuid.UUID, page activity.Page) ([]*activity.Event, error) {
	pos, err := r.db.List[eventPO](ctx, `
		SELECT * FROM user_events
		WHERE user_id = @user_id AND (@all OR id < @before)
		ORDER BY id DESC LIMIT @limit`,
		cask.Args{"user_id": userID, "all": page.Before == uuid.UUID{}, "before": page.Before, "limit": page.Limit})
	if err != nil {
		return nil, err
	}
	events := make([]*activity.Event, len(pos))
	for i, po := range pos {
		events[i] = &activity.Event{
			ID: po.ID, UserID: po.UserID, Kind: po.Kind, At: po.At,
			Client: activity.Client{IP: po.IP, UserAgent: po.UserAgent},
		}
	}
	return events, nil
}

func (r *EventRepository) DeleteBefore(ctx context.Context, t time.Time) (int64, error) {
	res, err := r.db.Exec(ctx, `DELETE FROM user_events WHERE at < @t`, cask.Args{"t": t})
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}
