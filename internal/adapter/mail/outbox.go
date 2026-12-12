package mail

import (
	"context"
	"database/sql"
	"encoding/json"
	"strings"

	"github.com/luminyra/cask"
	"github.com/luminyra/dove"
	"github.com/luminyra/dove/outbox"
	"github.com/luminyra/ward/internal/application/user/port"
)

// Topic is the outbox topic of ward's emails.
const Topic = "ward.email"

// Outbox implements port.Mailer by staging rendered mail in the dove
// outbox. Mail staged inside a transaction leaves only if it commits.
type Outbox struct {
	db  *cask.DB
	box *outbox.Outbox
}

func NewOutbox(db *cask.DB, box *outbox.Outbox) *Outbox {
	return &Outbox{db: db, box: box}
}

// Send stages m in the context's transaction, or in one of its own. The
// recipient is the ordering key, so mail that keeps failing holds back
// only its own recipient's.
func (o *Outbox) Send(ctx context.Context, m port.Mail) error {
	msg, err := render(m)
	if err != nil {
		return err
	}
	payload, err := json.Marshal(msg)
	if err != nil {
		return err
	}
	stage := func(ctx context.Context, tx *sql.Tx) error {
		return o.box.Publisher(tx).Publish(ctx, dove.Message{
			Topic: Topic, Key: strings.ToLower(m.To), Payload: payload,
		})
	}
	if tx := o.db.TxOf(ctx); tx != nil {
		return stage(ctx, tx)
	}
	return o.db.Tx(ctx, func(ctx context.Context) error { return stage(ctx, o.db.TxOf(ctx)) })
}
