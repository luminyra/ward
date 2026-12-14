package mail

import (
	"context"
	"errors"
	"log/slog"

	"github.com/luminyra/cask"
	"github.com/luminyra/dove"
	"github.com/luminyra/dove/smtp"
	"github.com/luminyra/ward/internal/application/accounts"
	"github.com/luminyra/ward/internal/domain/app"
)

// Topic is the outbox topic of ward's emails.
const Topic = "ward.email"

// Outbox implements accounts.Mailer by staging rendered mail in the dove
// outbox. Mail staged inside a transaction leaves only if it commits.
type Outbox struct {
	db        *cask.DB
	publisher dove.Publisher
	templates app.MailTemplateRepository
	logger    *slog.Logger
}

// NewOutbox stages mail with publisher, which must stage in the
// transaction of the publishing context, as the outbox's TxPublisher does
// with db.TxOf. An app's own template for an email, from templates, is used
// in place of ward's.
func NewOutbox(db *cask.DB, publisher dove.Publisher, templates app.MailTemplateRepository, logger *slog.Logger) *Outbox {
	return &Outbox{db: db, publisher: publisher, templates: templates, logger: logger}
}

// Send stages m in the context's transaction, or in one of its own.
func (o *Outbox) Send(ctx context.Context, m accounts.Mail) error {
	return o.db.Tx(ctx, func(ctx context.Context) error {
		msg, err := o.message(ctx, m)
		if err != nil {
			return err
		}
		return o.publisher.Publish(ctx, msg)
	})
}

// message renders m with the app's template, or with ward's when the app has
// none. A template of the app's that no longer works, say after an upgrade,
// is logged and ward's sent instead, so that no one is locked out by it.
func (o *Outbox) message(ctx context.Context, m accounts.Mail) (dove.Message, error) {
	custom, err := o.templates.Get(ctx, m.AppID, string(m.Template))
	switch {
	case err == nil:
		msg, err := renderCustom(custom, m)
		if err == nil {
			return msg, nil
		}
		o.logger.WarnContext(ctx, "app's mail template failed; ward's is sent",
			slog.String("app.id", m.AppID.String()), slog.String("template", custom.Name), slog.Any("error", err))
	case !errors.Is(err, app.ErrNoMailTemplate):
		return dove.Message{}, err
	}
	rendered, err := render(m)
	if err != nil {
		return dove.Message{}, err
	}
	return smtp.Message(Topic, rendered)
}

func renderCustom(t app.MailTemplate, m accounts.Mail) (dove.Message, error) {
	l, err := compile(t)
	if err != nil {
		return dove.Message{}, err
	}
	rendered, err := l.render(m)
	if err != nil {
		return dove.Message{}, err
	}
	return smtp.Message(Topic, rendered)
}
