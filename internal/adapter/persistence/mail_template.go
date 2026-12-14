package persistence

import (
	"context"
	"errors"
	"uuid"

	"github.com/luminyra/cask"
	"github.com/luminyra/ward/internal/domain/app"
)

type mailTemplatePO struct {
	AppID   uuid.UUID `db:"app_id,pk"`
	Name    string    `db:"name,pk"`
	Subject string    `db:"subject"`
	Body    string    `db:"body"`
}

func (po mailTemplatePO) toDomain() app.MailTemplate {
	return app.MailTemplate{Name: po.Name, Subject: po.Subject, Text: po.Body}
}

// MailTemplateRepository implements app.MailTemplateRepository.
type MailTemplateRepository struct {
	templates *cask.Table[mailTemplatePO]
}

// NewMailTemplateRepository keeps apps' templates in db.
func NewMailTemplateRepository(db *cask.DB) *MailTemplateRepository {
	return &MailTemplateRepository{templates: db.Table[mailTemplatePO]("mail_templates")}
}

func (r *MailTemplateRepository) Get(ctx context.Context, appID uuid.UUID, name string) (app.MailTemplate, error) {
	po, err := r.templates.Get(ctx, appID, name)
	if errors.Is(err, cask.ErrNotFound) {
		return app.MailTemplate{}, app.ErrNoMailTemplate
	}
	if err != nil {
		return app.MailTemplate{}, err
	}
	return po.toDomain(), nil
}

func (r *MailTemplateRepository) List(ctx context.Context, appID uuid.UUID) ([]app.MailTemplate, error) {
	pos, err := r.templates.Find(ctx, cask.Args{"app_id": appID})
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
	return r.templates.Upsert(ctx, &mailTemplatePO{AppID: appID, Name: t.Name, Subject: t.Subject, Body: t.Text})
}

func (r *MailTemplateRepository) Delete(ctx context.Context, appID uuid.UUID, name string) error {
	_, err := r.templates.DeleteWhere(ctx, cask.Args{"app_id": appID, "name": name})
	return err
}
