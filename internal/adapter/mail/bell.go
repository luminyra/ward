package mail

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"time"

	"github.com/luminyra/dove"
	"github.com/luminyra/dove/smtp"
	"github.com/luminyra/hail"
	"github.com/luminyra/ward/internal/adapter/webhook"
	"github.com/luminyra/ward/pkg/clock"
)

// Bell publishes staged mail by handing it to bell, the notification
// service, which sends it: a signed webhook, as https://www.standardwebhooks.com
// describes, whose ID is that of the message on each attempt, so that bell
// sends a mail once.
type Bell struct {
	endpoint hail.Endpoint
	send     hail.Handler
	clock    clock.Clock
	logger   *slog.Logger
	deliver  dove.Handler
}

// NewBell posts mail to endpoint, bell's ward.mail. middleware wraps the
// delivery of each message, the first outermost.
func NewBell(endpoint hail.Endpoint, clk clock.Clock, logger *slog.Logger, middleware ...dove.Middleware) *Bell {
	b := &Bell{endpoint: endpoint, send: webhook.NewSender().Send, clock: clk, logger: logger}
	b.deliver = b.post
	for _, m := range slices.Backward(middleware) {
		b.deliver = m(b.deliver)
	}
	return b
}

type bellBody struct {
	Type      string    `json:"type"`
	Timestamp time.Time `json:"timestamp"`
	Data      bellMail  `json:"data"`
}

type bellMail struct {
	AppID      string    `json:"appId"`
	Template   string    `json:"template"`
	To         string    `json:"to"`
	Subject    string    `json:"subject"`
	Text       string    `json:"text"`
	ExpireTime time.Time `json:"expireTime,omitzero"`
}

// unmarkedLifetime is how long the link of a mail staged by a ward that did
// not say what a mail holds is taken to work: as long as the shortest does.
const unmarkedLifetime = time.Hour

// Publish hands each message to bell in turn and stops at the first
// failure. A mail that bell answers it can never send, with 413 or 422,
// fails for good, as an error marked with dove.Permanent, which the relay
// makes a dead letter. Any other failure may pass, such as bell being down
// or its secret not yet the same as ward's.
func (b *Bell) Publish(ctx context.Context, msgs ...dove.Message) error {
	for _, msg := range msgs {
		if err := b.deliver(ctx, msg); err != nil {
			return err
		}
	}
	return nil
}

func (b *Bell) post(ctx context.Context, msg dove.Message) error {
	var m smtp.Mail
	if err := json.Unmarshal(msg.Payload, &m); err != nil {
		// The error may quote the mail.
		return dove.Permanent(errors.New("mail: unreadable message"))
	}
	k := kind(cmp.Or(msg.Headers[headerKind], string(linkKind)))
	expire, ok := expireTime(msg)
	if !ok && k != noticeKind {
		staged := msg.Time
		if staged.IsZero() {
			staged = b.clock.Now()
		}
		expire = staged.Add(unmarkedLifetime)
	}
	payload, err := json.Marshal(bellBody{Type: "mail." + string(k), Timestamp: b.clock.Now(), Data: bellMail{
		AppID: msg.Headers[headerApp], Template: msg.Headers[headerTemplate], To: m.To, Subject: m.Subject, Text: m.Text, ExpireTime: expire,
	}})
	if err != nil {
		return dove.Permanent(errors.New("mail: message does not encode"))
	}
	err = b.send(ctx, hail.Delivery{Endpoint: b.endpoint, Event: hail.Event{ID: msg.ID, Type: "mail." + string(k), Payload: payload}})
	if status, ok := errors.AsType[*hail.StatusError](err); ok {
		err = fmt.Errorf("mail: bell answered %d", status.Code)
		if status.Code == http.StatusRequestEntityTooLarge || status.Code == http.StatusUnprocessableEntity {
			return dove.Permanent(err)
		}
	}
	if err != nil {
		return err
	}
	b.logger.InfoContext(ctx, "mail handed to bell", slog.String("message_id", msg.ID), slog.String("template", msg.Headers[headerTemplate]))
	return nil
}
