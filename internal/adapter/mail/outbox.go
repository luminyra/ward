package mail

import (
	"context"
	"errors"
	"fmt"

	"github.com/luminyra/cask"
	"github.com/luminyra/dove"
	"github.com/luminyra/dove/smtp"
	"github.com/luminyra/ward/internal/application/accounts"
	"github.com/luminyra/ward/internal/application/codes"
	"github.com/luminyra/ward/internal/domain/app"
	"github.com/luminyra/ward/pkg/clock"
)

// Topic is the outbox topic of ward's emails.
const Topic = "ward.email"

// Outbox implements accounts.Mailer by staging rendered mail in the dove
// outbox. Mail staged inside a transaction leaves only if it commits.
type Outbox struct {
	db        *cask.DB
	publisher dove.Publisher
	templates app.MailTemplateRepository
	clock     clock.Clock
}

// NewOutbox stages mail with publisher, which must stage in the
// transaction of the publishing context, as the outbox's TxPublisher does
// with db.TxOf. An app's own template for an email, from templates, is used
// in place of ward's. The clock says when the link or code of a mail ends.
func NewOutbox(db *cask.DB, publisher dove.Publisher, templates app.MailTemplateRepository, clk clock.Clock) *Outbox {
	return &Outbox{db: db, publisher: publisher, templates: templates, clock: clk}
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

// SendCode implements codes.Sender for email addresses.
func (o *Outbox) SendCode(ctx context.Context, m codes.Message) error {
	return o.Send(ctx, accounts.Mail{
		AppID: m.AppID, AppName: m.AppName, Template: accounts.VerificationCodeMail, To: m.To.String(),
		Code: m.Code, CodeLifetime: m.Lifetime,
	})
}

// message renders m with the app's template, or, when the app has none, with
// ward's in the language of ctx.
func (o *Outbox) message(ctx context.Context, m accounts.Mail) (dove.Message, error) {
	template, err := o.templates.Get(ctx, m.AppID, string(m.Template))
	if errors.Is(err, app.ErrNoMailTemplate) {
		builtin, ok := builtinFor(accounts.LanguageFrom(ctx), m.Template)
		if !ok {
			return dove.Message{}, fmt.Errorf("mail: unknown template %q", m.Template)
		}
		template, err = builtin, nil
	}
	if err != nil {
		return dove.Message{}, err
	}
	msg, err := smtp.Message(Topic, render(template, m))
	if err != nil {
		return dove.Message{}, err
	}
	msg.Headers = headers(m, o.clock.Now())
	return msg, nil
}
