package mail

import (
	"context"

	"github.com/luminyra/cask"
	"github.com/luminyra/dove"
	"github.com/luminyra/dove/smtp"
	"github.com/luminyra/ward/internal/application/user/command"
)

// Topic is the outbox topic of ward's emails.
const Topic = "ward.email"

// Outbox implements command.Mailer by staging rendered mail in the dove
// outbox. Mail staged inside a transaction leaves only if it commits.
type Outbox struct {
	db        *cask.DB
	publisher dove.Publisher
}

// NewOutbox stages mail with publisher, which must stage in the
// transaction of the publishing context, as the outbox's TxPublisher does
// with db.TxOf.
func NewOutbox(db *cask.DB, publisher dove.Publisher) *Outbox {
	return &Outbox{db: db, publisher: publisher}
}

// Send stages m in the context's transaction, or in one of its own.
func (o *Outbox) Send(ctx context.Context, m command.Mail) error {
	rendered, err := render(m)
	if err != nil {
		return err
	}
	msg, err := smtp.Message(Topic, rendered)
	if err != nil {
		return err
	}
	return o.db.Tx(ctx, func(ctx context.Context) error { return o.publisher.Publish(ctx, msg) })
}
