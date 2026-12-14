package webhook

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"slices"
	"time"
	"uuid"

	"github.com/luminyra/dove"
	"github.com/luminyra/ward/internal/application/accounts"
	"github.com/luminyra/ward/internal/domain/session"
	"github.com/luminyra/ward/pkg/clock"
)

// sessionEnded is the type of event of an ended session.
const sessionEnded = "session.ended"

// endedSession is the body of a session.ended webhook.
type endedSession struct {
	Type      string    `json:"type"`
	Timestamp time.Time `json:"timestamp"`
	Data      endedData `json:"data"`
}

type endedData struct {
	AppID     uuid.UUID `json:"appId"`
	UserID    uuid.UUID `json:"userId"`
	SessionID uuid.UUID `json:"sessionId"`
	Reason    string    `json:"reason"`
	EndTime   time.Time `json:"endTime"`
	Device    device    `json:"device"`
}

type device struct {
	DeviceID   string `json:"deviceId"`
	Platform   string `json:"platform"`
	Name       string `json:"name"`
	Model      string `json:"model"`
	AppVersion string `json:"appVersion"`
}

// SessionStore is the session.Repository that Sessions watches, with the
// housekeeping that ends sessions too.
type SessionStore interface {
	session.Repository
	// EndExpired ends as session.Expired up to limit sessions whose refresh
	// token expired before now, and returns them.
	EndExpired(ctx context.Context, now time.Time, limit int) ([]*session.Session, error)
}

// Sessions is a session.Repository that stages a session.ended webhook for
// every session that ends through it, for whatever reason, in the
// transaction that ends it. Like those of Users, the webhooks of one user
// arrive in the order they happened. The queue looks up whether the app has
// a webhook when one is staged and leaves out those of apps without one.
type Sessions struct {
	SessionStore
	tx        accounts.Transactor
	publisher dove.Publisher
	clock     clock.Clock
}

// NewSessions watches repo. tx runs the transactions repo joins, and
// publisher must stage in the transaction of the publishing context.
func NewSessions(repo SessionStore, tx accounts.Transactor, publisher dove.Publisher, clk clock.Clock) *Sessions {
	return &Sessions{SessionStore: repo, tx: tx, publisher: publisher, clock: clk}
}

// UpdateByToken tells of a session that fn ended, also when fn ends it and
// reports session.ErrInvalidToken, which the repository keeps.
func (r *Sessions) UpdateByToken(ctx context.Context, digest [sha256.Size]byte,
	fn func(context.Context, *session.Session, session.Presented) error) error {
	return r.SessionStore.UpdateByToken(ctx, digest, func(ctx context.Context, s *session.Session, p session.Presented) error {
		return r.telling(ctx, s, func() error { return fn(ctx, s, p) })
	})
}

func (r *Sessions) Update(ctx context.Context, id uuid.UUID, fn func(context.Context, *session.Session) error) error {
	return r.SessionStore.Update(ctx, id, func(ctx context.Context, s *session.Session) error {
		return r.telling(ctx, s, func() error { return fn(ctx, s) })
	})
}

// telling runs change, then stages the webhook of s if change ended it and
// the repository is to keep the change.
func (r *Sessions) telling(ctx context.Context, s *session.Session, change func() error) error {
	open := s.EndedAt() == nil
	err := change()
	if !open || s.EndedAt() == nil || err != nil && !errors.Is(err, session.ErrInvalidToken) {
		return err
	}
	if stageErr := r.stage(ctx, s); stageErr != nil {
		return stageErr
	}
	return err
}

func (r *Sessions) End(ctx context.Context, userID, id uuid.UUID, now time.Time, reason session.EndReason) (*session.Session, error) {
	var ended *session.Session
	err := r.tx.Tx(ctx, func(ctx context.Context) error {
		var err error
		if ended, err = r.SessionStore.End(ctx, userID, id, now, reason); err != nil {
			return err
		}
		return r.stage(ctx, ended)
	})
	if err != nil {
		return nil, err
	}
	return ended, nil
}

func (r *Sessions) EndAllOfUser(ctx context.Context, userID, keep uuid.UUID, now time.Time, reason session.EndReason) ([]*session.Session, error) {
	return r.endMany(ctx, func(ctx context.Context) ([]*session.Session, error) {
		return r.SessionStore.EndAllOfUser(ctx, userID, keep, now, reason)
	})
}

func (r *Sessions) EndExpired(ctx context.Context, now time.Time, limit int) ([]*session.Session, error) {
	return r.endMany(ctx, func(ctx context.Context) ([]*session.Session, error) {
		return r.SessionStore.EndExpired(ctx, now, limit)
	})
}

func (r *Sessions) EndSignOn(ctx context.Context, userID, signOnID uuid.UUID, now time.Time, reason session.EndReason) ([]*session.Session, error) {
	return r.endMany(ctx, func(ctx context.Context) ([]*session.Session, error) {
		return r.SessionStore.EndSignOn(ctx, userID, signOnID, now, reason)
	})
}

func (r *Sessions) EndAllOfDeleted(ctx context.Context, userID uuid.UUID, now time.Time) ([]*session.Session, error) {
	return r.endMany(ctx, func(ctx context.Context) ([]*session.Session, error) {
		return r.SessionStore.EndAllOfDeleted(ctx, userID, now)
	})
}

func (r *Sessions) endMany(ctx context.Context, end func(context.Context) ([]*session.Session, error)) ([]*session.Session, error) {
	var ended []*session.Session
	err := r.tx.Tx(ctx, func(ctx context.Context) error {
		var err error
		if ended, err = end(ctx); err != nil {
			return err
		}
		return r.stage(ctx, ended...)
	})
	if err != nil {
		return nil, err
	}
	return ended, nil
}

// stage publishes the news of the ended sessions in one call: publishing
// locks the queue of each user at each app until the transaction ends, and
// one call takes those locks in one order, as the news of a user does, so
// that two transactions do not deadlock.
func (r *Sessions) stage(ctx context.Context, ended ...*session.Session) error {
	// A sign-on at ward's login page is no app's to know of.
	ended = slices.DeleteFunc(slices.Clone(ended), (*session.Session).IsSignOn)
	if len(ended) == 0 {
		return nil
	}
	msgs := make([]dove.Message, len(ended))
	for i, s := range ended {
		d := s.Device()
		body, err := json.Marshal(endedSession{Type: sessionEnded, Timestamp: r.clock.Now().UTC(), Data: endedData{
			AppID: s.AppID(), UserID: s.UserID(), SessionID: s.ID(), Reason: string(s.EndReason()), EndTime: s.EndedAt().UTC(),
			Device: device{DeviceID: d.ID, Platform: string(d.Platform), Name: d.Name, Model: d.Model, AppVersion: d.AppVersion},
		}})
		if err != nil {
			return err
		}
		msgs[i] = dove.Message{
			Topic: Topic, Key: s.UserID().String(), Payload: body,
			Headers: map[string]string{appHeader: s.AppID().String(), typeHeader: sessionEnded},
		}
	}
	return r.publisher.Publish(ctx, msgs...)
}
