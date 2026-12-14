package webhook

import (
	"context"
	"encoding/json"
	"fmt"
	"time"
	"uuid"

	"github.com/luminyra/cask"
	"github.com/luminyra/dove"
)

// Queue keeps webhooks in the database until they are sent. It stages them as
// a dove.Publisher and gives them to a Dispatcher.
type Queue struct{ db *cask.DB }

// NewQueue keeps webhooks in db.
func NewQueue(db *cask.DB) *Queue { return &Queue{db: db} }

// Publish stages each message in the transaction of ctx, unless its app has
// no webhook. The messages of one key are sent in the order their
// transactions commit: a second one waits for the first to end.
func (q *Queue) Publish(ctx context.Context, msgs ...dove.Message) error {
	return q.db.Tx(ctx, func(ctx context.Context) error {
		for _, m := range msgs {
			if err := q.add(ctx, m); err != nil {
				return err
			}
		}
		return nil
	})
}

func (q *Queue) add(ctx context.Context, m dove.Message) error {
	appID, err := uuid.Parse(m.Headers[appHeader])
	if err != nil {
		return fmt.Errorf("webhook: no app: %w", err)
	}
	headers, err := json.Marshal(m.Headers)
	if err != nil {
		return err
	}
	if m.ID == "" {
		m.ID = uuid.NewV7().String()
	}
	// Held until the transaction ends, so that a later seq of this key is
	// not committed, and sent, before an earlier one.
	if _, err := q.db.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended(@key, 0))`, cask.Args{"key": m.Key}); err != nil {
		return err
	}
	// Behind one that waits for a retry, this one waits with it.
	_, err = q.db.Exec(ctx, `
		INSERT INTO webhooks (id, app_id, subject, headers, body, due_at)
		SELECT @id, id, @subject, @headers, @body,
		       GREATEST(now(), (SELECT due_at FROM webhooks WHERE subject = @subject ORDER BY seq DESC LIMIT 1))
		FROM apps WHERE id = @app AND webhook_url <> ''`,
		cask.Args{"id": m.ID, "app": appID, "subject": m.Key, "headers": string(headers), "body": m.Payload})
	return err
}

// queued is a webhook due to be sent.
type queued struct {
	Seq      int64  `db:"seq"`
	ID       string `db:"id"`
	Subject  string `db:"subject"`
	Headers  []byte `db:"headers"`
	Body     []byte `db:"body"`
	Attempts int    `db:"attempts"`
	// Expired is set on one that is too old to be tried again.
	Expired bool `db:"expired"`
}

func (w queued) message() (dove.Message, error) {
	m := dove.Message{ID: w.ID, Topic: Topic, Key: w.Subject, Payload: w.Body}
	return m, json.Unmarshal(w.Headers, &m.Headers)
}

// head holds for a webhook w whose turn it is: none of its subject's is
// older.
const head = `NOT EXISTS (SELECT 1 FROM webhooks e WHERE e.subject = w.subject AND e.seq < w.seq)`

// waiting returns the apps that have webhooks to send now and that no one is
// sending.
func (q *Queue) waiting(ctx context.Context) ([]uuid.UUID, error) {
	// Asked every second, it goes to the pool itself, which traces nothing.
	// Each app's webhooks are looked for in the index of those due, which a
	// subquery that yields a value, unlike EXISTS, is sure to use.
	rows, err := q.db.Pool().QueryContext(ctx, `
		SELECT a.id FROM apps a
		WHERE NOT EXISTS (SELECT 1 FROM webhook_leases l WHERE l.app_id = a.id AND l.expires_at > now())
		  AND (SELECT w.seq FROM webhooks w WHERE w.app_id = a.id AND w.due_at <= now() AND `+head+`
		       ORDER BY w.due_at, w.seq LIMIT 1) IS NOT NULL`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var ids []uuid.UUID
	for rows.Next() {
		var id uuid.UUID
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

// claim takes the sending of an app's webhooks for owner, unless another
// holds it.
func (q *Queue) claim(ctx context.Context, appID, owner uuid.UUID, lease time.Duration) (bool, error) {
	return q.changed(ctx, `
		INSERT INTO webhook_leases AS l (app_id, owner, expires_at)
		VALUES (@app, @owner, now() + @lease * interval '1 microsecond')
		ON CONFLICT (app_id) DO UPDATE SET owner = excluded.owner, expires_at = excluded.expires_at
		WHERE l.expires_at <= now()`,
		cask.Args{"app": appID, "owner": owner, "lease": lease.Microseconds()})
}

// hold extends owner's lease to lease from now, and reports whether owner
// still had it. A short or zero lease gives it up.
func (q *Queue) hold(ctx context.Context, appID, owner uuid.UUID, lease time.Duration) (bool, error) {
	return q.changed(ctx, `
		UPDATE webhook_leases SET expires_at = now() + @lease * interval '1 microsecond'
		WHERE app_id = @app AND owner = @owner`,
		cask.Args{"app": appID, "owner": owner, "lease": lease.Microseconds()})
}

func (q *Queue) changed(ctx context.Context, query string, args cask.Args) (bool, error) {
	result, err := q.db.Exec(ctx, query, args)
	if err != nil {
		return false, err
	}
	n, err := result.RowsAffected()
	return n == 1, err
}

// due returns up to limit of an app's webhooks to send now, those longest
// due first, so that the ones tried again take turns with new ones, and at
// most one of a subject.
func (q *Queue) due(ctx context.Context, appID uuid.UUID, limit int, lifetime time.Duration) ([]queued, error) {
	return q.db.List[queued](ctx, `
		SELECT seq, id, subject, headers, body, attempts,
		       created_at <= now() - @lifetime * interval '1 microsecond' AS expired
		FROM webhooks w
		WHERE app_id = @app AND due_at <= now() AND `+head+`
		ORDER BY due_at, seq LIMIT @limit`,
		cask.Args{"app": appID, "limit": limit, "lifetime": lifetime.Microseconds()})
}

// remove forgets a webhook that was accepted or is given up.
func (q *Queue) remove(ctx context.Context, seq int64) error {
	_, err := q.db.Exec(ctx, `DELETE FROM webhooks WHERE seq = @seq`, cask.Args{"seq": seq})
	return err
}

// postpone counts a failed attempt at w and makes it due after wait, and with
// it the later ones of its subject: none can go before it, and one that is
// due costs every look for work.
func (q *Queue) postpone(ctx context.Context, w queued, wait time.Duration) error {
	_, err := q.db.Exec(ctx, `
		UPDATE webhooks SET
			attempts = attempts + CASE WHEN seq = @seq THEN 1 ELSE 0 END,
			due_at = now() + @wait * interval '1 microsecond'
		WHERE subject = @subject AND seq >= @seq`,
		cask.Args{"seq": w.Seq, "subject": w.Subject, "wait": wait.Microseconds()})
	return err
}

// expire forgets the webhooks older than age, and returns how many.
func (q *Queue) expire(ctx context.Context, age time.Duration) (int64, error) {
	result, err := q.db.Exec(ctx, `DELETE FROM webhooks WHERE created_at <= now() - @age * interval '1 microsecond'`,
		cask.Args{"age": age.Microseconds()})
	if err != nil {
		return 0, err
	}
	return result.RowsAffected()
}
