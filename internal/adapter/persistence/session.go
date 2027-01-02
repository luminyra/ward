package persistence

import (
	"cmp"
	"context"
	"crypto/sha256"
	"errors"
	"slices"
	"time"
	"uuid"

	"github.com/luminyra/cask"
	"github.com/luminyra/ward/internal/domain/activity"
	"github.com/luminyra/ward/internal/domain/session"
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
	LastUsedAt  *time.Time `db:"last_used_at"`
	DeviceID    string     `db:"device_id"`
	Platform    string     `db:"platform"`
	DeviceName  string     `db:"device_name"`
	DeviceModel string     `db:"device_model"`
	AppVersion  string     `db:"app_version"`
	EndReason   string     `db:"end_reason"`
	SignOn      bool       `db:"sign_on"`
	SignOnID    *uuid.UUID `db:"sign_on_id"`
	OrgID       *uuid.UUID `db:"organization_id"`
	// Confidential never changes after the session starts.
	Confidential bool `db:"confidential"`
	// AuthenticatedAt is null when the session's start says it.
	AuthenticatedAt *time.Time `db:"authenticated_at"`
	// ClientID is null, and Resource empty, for an app's own session. Neither
	// changes after the session starts.
	ClientID *uuid.UUID `db:"client_id"`
	Resource string     `db:"resource"`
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

// nullable is the column of an ID that may be zero for none.
func nullable(id uuid.UUID) *uuid.UUID {
	if id == (uuid.UUID{}) {
		return nil
	}
	return &id
}

func newSessionPO(s *session.Session) sessionPO {
	digest, used, device := s.Token(), s.LastUsedAt(), s.Device()
	var authenticated *time.Time
	if at := s.AuthenticatedAt(); !at.Equal(s.CreatedAt()) {
		authenticated = &at
	}
	return sessionPO{
		AuthenticatedAt: authenticated, ClientID: nullable(s.ClientID()), Resource: s.Resource(),
		SignOn: s.IsSignOn(), Confidential: s.IsConfidential(), SignOnID: nullable(s.SignOnID()), OrgID: nullable(s.Organization()),
		IP: s.Client().IP, UserAgent: s.Client().UserAgent, LastUsedAt: &used,
		ID: s.ID(), AppID: s.AppID(), UserID: s.UserID(), TokenDigest: digest[:], TokenExpiresAt: s.TokenExpiresAt(),
		CreatedAt: s.CreatedAt(), ExpiresAt: s.ExpiresAt(), EndedAt: s.EndedAt(), EndReason: string(s.EndReason()),
		DeviceID: device.ID, Platform: string(device.Platform), DeviceName: device.Name, DeviceModel: device.Model,
		AppVersion: device.AppVersion,
	}
}

func (po sessionPO) toDomain() *session.Session {
	s := session.Restore(po.ID, po.AppID, po.UserID, po.CreatedAt, po.ExpiresAt, nil,
		[sha256.Size]byte(po.TokenDigest), po.TokenExpiresAt)
	// A session from before uses were recorded has none to restore.
	if po.LastUsedAt != nil {
		s.Seen(activity.Client{IP: po.IP, UserAgent: po.UserAgent}, *po.LastUsedAt)
	}
	s.SetDevice(session.Device{
		ID: po.DeviceID, Platform: session.Platform(po.Platform), Name: po.DeviceName, Model: po.DeviceModel,
		AppVersion: po.AppVersion,
	})
	if po.SignOn {
		s.MakeSignOn()
	}
	if po.SignOnID != nil {
		s.StartFrom(*po.SignOnID)
	}
	if po.Confidential {
		s.MakeConfidential()
	}
	if po.AuthenticatedAt != nil {
		s.AuthenticatedOn(*po.AuthenticatedAt)
	}
	if po.OrgID != nil {
		s.SwitchOrganization(*po.OrgID)
	}
	if po.ClientID != nil {
		s.GiveTo(*po.ClientID, po.Resource)
	}
	if po.EndedAt != nil {
		s.End(*po.EndedAt, session.EndReason(po.EndReason))
	}
	return s
}

func toDomain(pos []sessionPO) []*session.Session {
	sessions := make([]*session.Session, len(pos))
	for i, po := range pos {
		sessions[i] = po.toDomain()
	}
	return sessions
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
func (r *SessionRepository) UpdateByToken(ctx context.Context, digest [sha256.Size]byte,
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
		if err := r.save(ctx, &next); err != nil {
			return err
		}
		if s.Token() == [sha256.Size]byte(po.TokenDigest) {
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

// save writes what can change of a session.
func (r *SessionRepository) save(ctx context.Context, po *sessionPO) error {
	return r.sessions.Update(ctx, po, &po.TokenDigest, &po.TokenExpiresAt, &po.ExpiresAt, &po.EndedAt, &po.EndReason,
		&po.IP, &po.UserAgent, &po.LastUsedAt, &po.OrgID)
}

// Update locks the session row and saves what fn changed, which may not
// include its tokens.
func (r *SessionRepository) Update(ctx context.Context, id uuid.UUID, fn func(context.Context, *session.Session) error) error {
	return r.db.Tx(ctx, func(ctx context.Context) error {
		po, err := r.sessions.First(ctx, cask.Args{"id": id}, cask.ForUpdate())
		if errors.Is(err, cask.ErrNotFound) {
			return session.ErrNotFound
		}
		if err != nil {
			return err
		}
		s := po.toDomain()
		if err := fn(ctx, s); err != nil {
			return err
		}
		next := newSessionPO(s)
		return r.save(ctx, &next)
	})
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
	return toDomain(pos), nil
}

func (r *SessionRepository) End(ctx context.Context, userID, id uuid.UUID, now time.Time, reason session.EndReason) (*session.Session, error) {
	ended, err := r.end(ctx, `id = @id AND user_id = @user_id`,
		cask.Args{"id": id, "user_id": userID, "now": now, "reason": string(reason)})
	if err != nil {
		return nil, err
	}
	if len(ended) == 0 {
		return nil, session.ErrNotFound
	}
	return ended[0], nil
}

func (r *SessionRepository) EndAllOfUser(ctx context.Context, userID, keep uuid.UUID, now time.Time, reason session.EndReason) ([]*session.Session, error) {
	return r.end(ctx, `user_id = @user_id AND id <> @keep`,
		cask.Args{"user_id": userID, "keep": keep, "now": now, "reason": string(reason)})
}

// MoveSignOn makes the sessions started from the sign-on from count as
// started from to.
func (r *SessionRepository) MoveSignOn(ctx context.Context, userID, from, to uuid.UUID) error {
	_, err := r.db.Exec(ctx, `UPDATE sessions SET sign_on_id = @to WHERE user_id = @user_id AND sign_on_id = @from`,
		cask.Args{"user_id": userID, "from": from, "to": to})
	return err
}

func (r *SessionRepository) EndSignOn(ctx context.Context, userID, signOnID uuid.UUID, now time.Time, reason session.EndReason) ([]*session.Session, error) {
	return r.end(ctx, `user_id = @user_id AND (id = @sign_on OR sign_on_id = @sign_on)`,
		cask.Args{"user_id": userID, "sign_on": signOnID, "now": now, "reason": string(reason)})
}

func byCreation(a, b sessionPO) int {
	return cmp.Or(a.CreatedAt.Compare(b.CreatedAt), a.ID.Compare(b.ID))
}

// end ends the sessions that where selects and that are open at @now, and
// returns them, in order of creation.
func (r *SessionRepository) end(ctx context.Context, where string, args cask.Args) ([]*session.Session, error) {
	var pos []sessionPO
	err := r.db.Tx(ctx, func(ctx context.Context) error {
		var err error
		pos, err = r.db.List[sessionPO](ctx, `
			UPDATE sessions SET ended_at = @now, end_reason = @reason
			WHERE `+where+` AND ended_at IS NULL AND token_expires_at > @now AND expires_at > @now
			RETURNING *`, args)
		return err
	})
	if err != nil {
		return nil, err
	}
	slices.SortFunc(pos, byCreation)
	return toDomain(pos), nil
}

// EndExpired ends as session.Expired, at the time their refresh token
// expired, up to limit sessions that nobody ended before it did, and returns
// them in that order. A refresh token never outlives its session, so its expiry covers
// that of the session.
func (r *SessionRepository) EndExpired(ctx context.Context, now time.Time, limit int) ([]*session.Session, error) {
	var pos []sessionPO
	err := r.db.Tx(ctx, func(ctx context.Context) error {
		var err error
		pos, err = r.db.List[sessionPO](ctx, `
			UPDATE sessions SET ended_at = token_expires_at, end_reason = @reason
			WHERE id IN (
				SELECT id FROM sessions WHERE ended_at IS NULL AND token_expires_at <= @now
				ORDER BY token_expires_at LIMIT @limit FOR UPDATE SKIP LOCKED)
			RETURNING *`, cask.Args{"now": now, "limit": limit, "reason": string(session.Expired)})
		return err
	})
	if err != nil {
		return nil, err
	}
	slices.SortFunc(pos, func(a, b sessionPO) int {
		return cmp.Or(a.TokenExpiresAt.Compare(b.TokenExpiresAt), a.ID.Compare(b.ID))
	})
	return toDomain(pos), nil
}

func (r *SessionRepository) EndAllOfDeleted(ctx context.Context, userID uuid.UUID, now time.Time) ([]*session.Session, error) {
	var pos []sessionPO
	err := r.db.Tx(ctx, func(ctx context.Context) error {
		var err error
		pos, err = r.db.List[sessionPO](ctx, `
			UPDATE sessions SET ended_at = LEAST(token_expires_at, @now),
				end_reason = CASE WHEN token_expires_at <= @now THEN @expired ELSE @deleted END
			WHERE user_id = @user_id AND ended_at IS NULL
			RETURNING *`, cask.Args{"user_id": userID, "now": now,
			"expired": string(session.Expired), "deleted": string(session.UserDeleted)})
		return err
	})
	if err != nil {
		return nil, err
	}
	slices.SortFunc(pos, byCreation)
	return toDomain(pos), nil
}

// DeleteExpired removes ended sessions that are past their lifetime, or
// ended a day ago, with their tokens. Until then a replaced token still fails
// as reused rather than as unknown, which reads the same to a client. It
// leaves those nobody has ended for EndExpired, which tells of them.
func (r *SessionRepository) DeleteExpired(ctx context.Context, now time.Time) (int64, error) {
	// A sign-on stays while a session started from it is open, so that the
	// browser's cookie can still sign that out.
	res, err := r.db.Exec(ctx, `
		DELETE FROM sessions s WHERE (s.ended_at < @ended OR (s.ended_at IS NOT NULL AND s.expires_at < @now))
			AND NOT (s.sign_on AND EXISTS (SELECT 1 FROM sessions c WHERE c.sign_on_id = s.id AND c.ended_at IS NULL))`,
		cask.Args{"now": now, "ended": now.Add(-24 * time.Hour)})
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}
