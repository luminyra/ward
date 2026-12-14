package persistence

import (
	"context"
	"errors"
	"uuid"

	"github.com/luminyra/cask"
	"github.com/luminyra/ward/internal/domain/app"
)

type mailTemplatePO struct {
	Name    string `db:"name"`
	Subject string `db:"subject"`
	Body    string `db:"body"`
}

func (po mailTemplatePO) toDomain() app.MailTemplate {
	return app.MailTemplate{Name: po.Name, Subject: po.Subject, Text: po.Body}
}

// MailTemplateRepository implements app.MailTemplateRepository.
type MailTemplateRepository struct {
	db *cask.DB
}

// NewMailTemplateRepository keeps apps' templates in db.
func NewMailTemplateRepository(db *cask.DB) *MailTemplateRepository {
	return &MailTemplateRepository{db: db}
}

func (r *MailTemplateRepository) Get(ctx context.Context, appID uuid.UUID, name string) (app.MailTemplate, error) {
	po, err := r.db.Get[mailTemplatePO](ctx, `
		SELECT name, subject, body FROM mail_templates WHERE app_id = @app_id AND name = @name`,
		cask.Args{"app_id": appID, "name": name})
	if errors.Is(err, cask.ErrNotFound) {
		return app.MailTemplate{}, app.ErrNoMailTemplate
	}
	if err != nil {
		return app.MailTemplate{}, err
	}
	return po.toDomain(), nil
}

func (r *MailTemplateRepository) List(ctx context.Context, appID uuid.UUID) ([]app.MailTemplate, error) {
	pos, err := r.db.List[mailTemplatePO](ctx, `
		SELECT name, subject, body FROM mail_templates WHERE app_id = @app_id ORDER BY name`,
		cask.Args{"app_id": appID})
	if err != nil {
		return nil, err
	}
	templates := make([]app.MailTemplate, len(pos))
	for i, po := range pos {
		templates[i] = po.toDomain()
	}
	return templates, nil
}

func (r *MailTemplateRepository) Put(ctx context.Context, appID uuid.UUID, t app.MailTemplate) error {
	_, err := r.db.Exec(ctx, `
		INSERT INTO mail_templates (app_id, name, subject, body) VALUES (@app_id, @name, @subject, @body)
		ON CONFLICT (app_id, name) DO UPDATE SET subject = excluded.subject, body = excluded.body`,
		cask.Args{"app_id": appID, "name": t.Name, "subject": t.Subject, "body": t.Text})
	return err
}

func (r *MailTemplateRepository) Delete(ctx context.Context, appID uuid.UUID, name string) error {
	_, err := r.db.Exec(ctx, `DELETE FROM mail_templates WHERE app_id = @app_id AND name = @name`,
		cask.Args{"app_id": appID, "name": name})
	return err
}
