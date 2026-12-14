package persistence

import (
	"context"
	"time"
	"uuid"

	"github.com/luminyra/cask"
	"github.com/luminyra/ward/internal/domain/session"
)

type pushPO struct {
	SessionID   uuid.UUID `db:"session_id"`
	Provider    string    `db:"provider"`
	Token       string    `db:"token"`
	Environment string    `db:"environment"`
	SetAt       time.Time `db:"set_at"`
}

// holderPO is the session of a push token.
type holderPO struct {
	SessionID uuid.UUID `db:"session_id"`
}

// changePO is a session with one of the providers it has a token of, empty
// when it has none.
type changePO struct {
	AppID    uuid.UUID `db:"app_id"`
	UserID   uuid.UUID `db:"user_id"`
	Provider string    `db:"provider"`
}

// PushRepository implements session.PushRepository.
type PushRepository struct{ db *cask.DB }

// NewPushRepository keeps push tokens in db.
func NewPushRepository(db *cask.DB) *PushRepository { return &PushRepository{db: db} }

func (r *PushRepository) Put(ctx context.Context, appID uuid.UUID, p session.PushRegistration) ([]session.PushChange, error) {
	args := cask.Args{"session": p.SessionID, "provider": string(p.Provider), "app": appID,
		"token": p.Token, "environment": string(p.Environment), "at": p.SetAt}
	var changed []session.PushChange
	err := r.db.Tx(ctx, func(ctx context.Context) error {
		had, err := r.db.List[pushPO](ctx, `
			DELETE FROM push_tokens WHERE session_id = @session AND provider = @provider
			RETURNING session_id, provider, token, environment, set_at`, args)
		if err != nil {
			return err
		}
		// Its own gone, whoever still holds the token is another session.
		touched, err := r.db.List[holderPO](ctx, `
			DELETE FROM push_tokens WHERE app_id = @app AND provider = @provider AND token = @token
			RETURNING session_id`, args)
		if err != nil {
			return err
		}
		// Of sessions registering one token at once, the last to commit has it.
		if _, err := r.db.Exec(ctx, `
			INSERT INTO push_tokens (session_id, provider, app_id, token, environment, set_at)
			VALUES (@session, @provider, @app, @token, @environment, @at)
			ON CONFLICT (app_id, provider, token) DO UPDATE
			SET session_id = excluded.session_id, environment = excluded.environment, set_at = excluded.set_at`, args); err != nil {
			return err
		}
		if len(had) == 0 || had[0].Token != p.Token || had[0].Environment != string(p.Environment) {
			touched = append(touched, holderPO{p.SessionID})
		}
		changed, err = r.changes(ctx, p.SetAt, touched)
		return err
	})
	return changed, err
}

func (r *PushRepository) Remove(ctx context.Context, sessionID uuid.UUID, provider session.PushProvider,
	now time.Time) ([]session.PushChange, error) {
	return r.forget(ctx, now, `
		DELETE FROM push_tokens WHERE session_id = @session AND (@provider = '' OR provider = @provider)
		RETURNING session_id`, cask.Args{"session": sessionID, "provider": string(provider)})
}

func (r *PushRepository) Drop(ctx context.Context, appID uuid.UUID, provider session.PushProvider, token string,
	now time.Time) ([]session.PushChange, error) {
	return r.forget(ctx, now, `
		DELETE FROM push_tokens WHERE app_id = @app AND provider = @provider AND token = @token
		RETURNING session_id`, cask.Args{"app": appID, "provider": string(provider), "token": token})
}

// forget runs a delete that returns the session of each token it removed.
func (r *PushRepository) forget(ctx context.Context, now time.Time, query string, args cask.Args) ([]session.PushChange, error) {
	var changed []session.PushChange
	err := r.db.Tx(ctx, func(ctx context.Context) error {
		touched, err := r.db.List[holderPO](ctx, query, args)
		if err != nil {
			return err
		}
		changed, err = r.changes(ctx, now, touched)
		return err
	})
	return changed, err
}

// changes describes those of the sessions that are open at now, each once.
func (r *PushRepository) changes(ctx context.Context, now time.Time, touched []holderPO) ([]session.PushChange, error) {
	var changed []session.PushChange
	seen := map[uuid.UUID]bool{}
	for _, t := range touched {
		if seen[t.SessionID] {
			continue
		}
		seen[t.SessionID] = true
		rows, err := r.db.List[changePO](ctx, `
			SELECT s.app_id, s.user_id, COALESCE(p.provider, '') AS provider
			FROM sessions s LEFT JOIN push_tokens p ON p.session_id = s.id
			WHERE s.id = @session AND s.ended_at IS NULL AND s.token_expires_at > @now AND s.expires_at > @now
			ORDER BY p.provider`, cask.Args{"session": t.SessionID, "now": now})
		if err != nil {
			return nil, err
		}
		if len(rows) == 0 {
			continue
		}
		c := session.PushChange{AppID: rows[0].AppID, UserID: rows[0].UserID, SessionID: t.SessionID, Providers: []session.PushProvider{}}
		for _, row := range rows {
			if row.Provider != "" {
				c.Providers = append(c.Providers, session.PushProvider(row.Provider))
			}
		}
		changed = append(changed, c)
	}
	return changed, nil
}

func (r *PushRepository) OfUser(ctx context.Context, userID uuid.UUID, now time.Time) ([]session.PushRegistration, error) {
	pos, err := r.db.List[pushPO](ctx, `
		SELECT p.session_id, p.provider, p.token, p.environment, p.set_at
		FROM push_tokens p JOIN sessions s ON s.id = p.session_id
		WHERE s.user_id = @user_id AND s.ended_at IS NULL AND s.token_expires_at > @now AND s.expires_at > @now
		ORDER BY s.created_at, s.id, p.provider`, cask.Args{"user_id": userID, "now": now})
	if err != nil {
		return nil, err
	}
	registrations := make([]session.PushRegistration, len(pos))
	for i, po := range pos {
		registrations[i] = session.PushRegistration{
			SessionID: po.SessionID,
			Provider:  session.PushProvider(po.Provider), Token: po.Token,
			Environment: session.PushEnvironment(po.Environment),
			SetAt:       po.SetAt,
		}
	}
	return registrations, nil
}
