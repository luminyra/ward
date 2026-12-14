package persistence

import (
	"context"
	"errors"
	"time"
	"uuid"

	"github.com/luminyra/cask"
	"github.com/luminyra/ward/internal/domain/activity"
	"github.com/luminyra/ward/internal/domain/session"
	"github.com/luminyra/ward/pkg/token"
)

type sessionPO struct {
	ID             uuid.UUID  `db:"id,pk"`
	AppID          uuid.UUID  `db:"app_id"`
	UserID         uuid.UUID  `db:"user_id"`
	TokenDigest    []byte     `db:"token_digest"`
	TokenExpiresAt time.Time  `db:"token_expires_at"`
	CreatedAt      time.Time  `db:"created_at"`
	ExpiresAt      time.Time  `db:"expires_at"`
	EndedAt        *time.Time `db:"ended_at"`
	IP             string     `db:"ip"`
	UserAgent      string     `db:"user_agent"`
	// LastUsedAt is null for sessions started before it was kept.
	LastUsedAt *time.Time `db:"last_used_at"`
}

type sessionTokenPO struct {
	Digest     []byte     `db:"digest,pk"`
	SessionID  uuid.UUID  `db:"session_id"`
	ReplacedAt *time.Time `db:"replaced_at"`
}

// presentedSessionPO is a session with the state of the token it was
// found by.
type presentedSessionPO struct {
	sessionPO
	PresentedReplacedAt *time.Time `db:"presented_replaced_at"`
}

func newSessionPO(s *session.Session) sessionPO {
	digest, used := s.Token(), s.LastUsedAt()
	return sessionPO{
		IP: s.Client().IP, UserAgent: s.Client().UserAgent, LastUsedAt: &used,
		ID: s.ID(), AppID: s.AppID(), UserID: s.UserID(), TokenDigest: digest[:], TokenExpiresAt: s.TokenExpiresAt(),
		CreatedAt: s.CreatedAt(), ExpiresAt: s.ExpiresAt(), EndedAt: s.EndedAt(),
	}
}

func (po sessionPO) toDomain() *session.Session {
	s := session.Restore(po.ID, po.AppID, po.UserID, po.CreatedAt, po.ExpiresAt, po.EndedAt,
		token.Digest(po.TokenDigest), po.TokenExpiresAt)
	used := po.CreatedAt
	if po.LastUsedAt != nil {
		used = *po.LastUsedAt
	}
	s.Seen(activity.Client{IP: po.IP, UserAgent: po.UserAgent}, used)
	return s
}

// SessionRepository implements session.Repository.
type SessionRepository struct {
	db       *cask.DB
	sessions *cask.Table[sessionPO]
	tokens   *cask.Table[sessionTokenPO]
}

// NewSessionRepository keeps sessions in db.
func NewSessionRepository(db *cask.DB) *SessionRepository {
	return &SessionRepository{db: db, sessions: db.Table[sessionPO]("sessions"), tokens: db.Table[sessionTokenPO]("session_tokens")}
}

func (r *SessionRepository) Add(ctx context.Context, s *session.Session) error {
	return r.db.Tx(ctx, func(ctx context.Context) error {
		po := newSessionPO(s)
		if err := r.sessions.Insert(ctx, &po); err != nil {
			return err
		}
		return r.tokens.Insert(ctx, &sessionTokenPO{Digest: po.TokenDigest, SessionID: po.ID})
	})
}

// UpdateByToken locks the session row, runs fn in the same transaction and
// saves the session if fn accepts or refuses the token, then reports the
// refusal. Another error of fn rolls back and reaches the transaction as it
// is, so that a deadlock is retried.
func (r *SessionRepository) UpdateByToken(ctx context.Context, digest token.Digest,
	fn func(context.Context, *session.Session, session.Presented) error) error {
	var fnErr error
	err := r.db.Tx(ctx, func(ctx context.Context) error {
		po, err := r.db.Get[presentedSessionPO](ctx, `
			SELECT s.*, t.replaced_at AS presented_replaced_at
			FROM sessions s JOIN session_tokens t ON t.session_id = s.id
			WHERE t.digest = @digest FOR UPDATE OF s`, cask.Args{"digest": digest[:]})
		if errors.Is(err, cask.ErrNotFound) {
			return session.ErrInvalidToken
		}
		if err != nil {
			return err
		}
		s := po.toDomain()
		fnErr = fn(ctx, s, session.Presented{Digest: digest, ReplacedAt: po.PresentedReplacedAt})
		if fnErr != nil && !errors.Is(fnErr, session.ErrInvalidToken) {
			return fnErr
		}
		next := newSessionPO(s)
		if err := r.sessions.Update(ctx, &next, &next.TokenDigest, &next.TokenExpiresAt, &next.EndedAt,
			&next.IP, &next.UserAgent, &next.LastUsedAt); err != nil {
			return err
		}
		if s.Token() == token.Digest(po.TokenDigest) {
			return nil
		}
		if at, ok := s.Rotated(); ok {
			if _, err := r.db.Exec(ctx, `
				UPDATE session_tokens SET replaced_at = @at WHERE session_id = @id AND replaced_at IS NULL`,
				cask.Args{"at": at, "id": next.ID}); err != nil {
				return err
			}
		}
		return r.tokens.Insert(ctx, &sessionTokenPO{Digest: next.TokenDigest, SessionID: next.ID})
	})
	if err != nil {
		return err
	}
	return fnErr
}

func (r *SessionRepository) Get(ctx context.Context, id uuid.UUID) (*session.Session, error) {
	po, err := r.sessions.First(ctx, cask.Args{"id": id})
	if errors.Is(err, cask.ErrNotFound) {
		return nil, session.ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return po.toDomain(), nil
}

func (r *SessionRepository) OpenOfUser(ctx context.Context, userID uuid.UUID, now time.Time) ([]*session.Session, error) {
	pos, err := r.db.List[sessionPO](ctx, `
		SELECT * FROM sessions
		WHERE user_id = @user_id AND ended_at IS NULL AND token_expires_at > @now AND expires_at > @now
		ORDER BY created_at, id`, cask.Args{"user_id": userID, "now": now})
	if err != nil {
		return nil, err
	}
	sessions := make([]*session.Session, len(pos))
	for i, po := range pos {
		sessions[i] = po.toDomain()
	}
	return sessions, nil
}

func (r *SessionRepository) End(ctx context.Context, userID, id uuid.UUID, now time.Time) error {
	res, err := r.db.Exec(ctx, `
		UPDATE sessions SET ended_at = @now WHERE id = @id AND user_id = @user_id AND ended_at IS NULL`,
		cask.Args{"now": now, "id": id, "user_id": userID})
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil || n > 0 {
		return err
	}
	return session.ErrNotFound
}

func (r *SessionRepository) EndAllOfUser(ctx context.Context, userID, keep uuid.UUID, now time.Time) error {
	_, err := r.db.Exec(ctx, `
		UPDATE sessions SET ended_at = @now WHERE user_id = @user_id AND id <> @keep AND ended_at IS NULL`,
		cask.Args{"now": now, "user_id": userID, "keep": keep})
	return err
}

// DeleteExpired removes sessions past their lifetime, and ended sessions a
// day after they ended, with their tokens. Until then a replaced token
// still fails as reused rather than as unknown, which reads the same to a
// client.
func (r *SessionRepository) DeleteExpired(ctx context.Context, now time.Time) (int64, error) {
	res, err := r.db.Exec(ctx, `DELETE FROM sessions WHERE expires_at < @now OR ended_at < @ended`,
		cask.Args{"now": now, "ended": now.Add(-24 * time.Hour)})
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}
