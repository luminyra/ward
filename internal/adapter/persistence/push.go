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

// PushRepository implements session.PushRepository.
type PushRepository struct{ db *cask.DB }

// NewPushRepository keeps push tokens in db.
func NewPushRepository(db *cask.DB) *PushRepository { return &PushRepository{db: db} }

func (r *PushRepository) Put(ctx context.Context, appID uuid.UUID, p session.PushRegistration) error {
	return r.db.Tx(ctx, func(ctx context.Context) error {
		if err := r.Remove(ctx, p.SessionID, p.Provider); err != nil {
			return err
		}
		// Of sessions registering one token at once, the last to commit has it.
		_, err := r.db.Exec(ctx, `
			INSERT INTO push_tokens (session_id, provider, app_id, token, environment, set_at)
			VALUES (@session, @provider, @app, @token, @environment, @at)
			ON CONFLICT (app_id, provider, token) DO UPDATE
			SET session_id = excluded.session_id, environment = excluded.environment, set_at = excluded.set_at`,
			cask.Args{"session": p.SessionID, "provider": string(p.Provider), "app": appID,
				"token": p.Token, "environment": string(p.Environment), "at": p.SetAt})
		return err
	})
}

func (r *PushRepository) Remove(ctx context.Context, sessionID uuid.UUID, provider session.PushProvider) error {
	_, err := r.db.Exec(ctx, `
		DELETE FROM push_tokens WHERE session_id = @session AND (@provider = '' OR provider = @provider)`,
		cask.Args{"session": sessionID, "provider": string(provider)})
	return err
}

func (r *PushRepository) Drop(ctx context.Context, appID uuid.UUID, provider session.PushProvider, token string) error {
	_, err := r.db.Exec(ctx, `
		DELETE FROM push_tokens WHERE app_id = @app AND provider = @provider AND token = @token`,
		cask.Args{"app": appID, "provider": string(provider), "token": token})
	return err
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
