// Package sms hands one-time codes to an endpoint that texts them, since
// ward talks to no SMS provider itself. The request is a signed webhook, as
// https://www.standardwebhooks.com describes, queued in the transaction that
// makes the code.
package sms

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log/slog"
	"time"
	"uuid"

	"github.com/luminyra/cask"
	"github.com/luminyra/hail"
	"github.com/luminyra/resil"
	"github.com/luminyra/ward/internal/adapter/webhook"
	"github.com/luminyra/ward/internal/application/accounts"
	"github.com/luminyra/ward/internal/application/codes"
	"github.com/luminyra/ward/internal/domain/challenge"
	"github.com/luminyra/ward/pkg/clock"
)

// Table is the table of the queue. hail keeps its leases in
// text_messages_leases.
const Table = "text_messages"

// The types of the request's body: a code to deliver, or a notice to word.
const (
	codeType   = "sms.code"
	noticeType = "sms.notice"
)

// Enqueuer stages events in the transaction of the context, as a
// *hail.Queue does when given no transaction of its own.
type Enqueuer interface {
	Enqueue(ctx context.Context, tx *sql.Tx, events ...hail.Event) error
}

// NewQueue keeps text messages in db until the endpoint takes them. inject,
// when set, stores the trace context of each Enqueue with the message, such
// as otelhail.Inject.
func NewQueue(db *cask.DB, inject func(context.Context, map[string]string)) (*hail.Queue, error) {
	return hail.NewQueue(db.Pool(), hail.QueueConfig{Table: Table, TxOf: db.TxOf, Inject: inject})
}

// Sender implements codes.Sender for phone numbers.
type Sender struct {
	queue Enqueuer
	clock clock.Clock
}

// NewSender stages messages in queue.
func NewSender(queue Enqueuer, clk clock.Clock) *Sender { return &Sender{queue: queue, clock: clk} }

type body struct {
	Type      string    `json:"type"`
	Timestamp time.Time `json:"timestamp"`
	Data      data      `json:"data"`
}

type data struct {
	AppID   uuid.UUID `json:"appId"`
	AppName string    `json:"appName"`
	To      string    `json:"to"`
	Code    string    `json:"code,omitempty"`
	// Purpose is sign_in or change_phone for a code, and phone_changed for a
	// notice; Language is the BCP 47 tag of the request's language, for the
	// wording of the message.
	Purpose    challenge.Purpose `json:"purpose"`
	Language   string            `json:"language"`
	ExpireTime time.Time         `json:"expireTime,omitzero"`
}

// SendCode stages the message in the transaction of ctx.
func (s *Sender) SendCode(ctx context.Context, m codes.Message) error {
	now := s.clock.Now().UTC()
	message := body{Type: noticeType, Timestamp: now, Data: data{
		AppID: m.AppID, AppName: m.AppName, To: m.To.String(), Purpose: m.Purpose, Language: accounts.LanguageFrom(ctx),
	}}
	if m.Code != "" {
		message.Type, message.Data.Code, message.Data.ExpireTime = codeType, m.Code, now.Add(m.Lifetime)
	}
	encoded, err := json.Marshal(message)
	if err != nil {
		return err
	}
	expire := cmp.Or(message.Data.ExpireTime, now.Add(noticeLifetime))
	return s.queue.Enqueue(ctx, nil, hail.Event{
		Tenant: m.AppID.String(), Type: message.Type, Payload: encoded, Headers: map[string]string{headerExpire: expire.Format(time.RFC3339Nano)},
	})
}

// headerExpire, kept with a message and not sent, says when it is too late for
// it: when its code no longer works, or noticeLifetime after a notice.
const (
	headerExpire   = "expire"
	noticeLifetime = challenge.Lifetime
)

var errExpired = errors.New("sms: too late for this message")

// unexpired gives up the messages that are too late, rather than text a code
// that no longer works. One staged by a ward that did not say when is sent.
func unexpired(send hail.Handler) hail.Handler {
	return func(ctx context.Context, d hail.Delivery) error {
		if at, err := time.Parse(time.RFC3339Nano, d.Event.Headers[headerExpire]); err == nil && !time.Now().Before(at) {
			return resil.Stop(errExpired)
		}
		return send(ctx, d)
	}
}

// NewDispatcher posts the messages of queue to the endpoint, as ward posts
// webhooks: the operator names it, so it may be on a private network. A
// message that is not accepted is tried again until its code no longer works.
func NewDispatcher(queue *hail.Queue, endpoint hail.Endpoint, logger *slog.Logger, cfg hail.DispatcherConfig) (*hail.Dispatcher, error) {
	sender := webhook.NewSender()
	cfg.Send, cfg.Timeout = unexpired(sender.Send), sender.Timeout
	// hail speaks of webhooks: say which queue.
	cfg.Logger = logger.With(slog.String("queue", Table))
	// Each message says itself when it is too late for it.
	cfg.Lifetime = challenge.MostLifetime
	cfg.Retry.MaxDelay = time.Minute
	return hail.NewDispatcher(queue, hail.ResolverFunc(func(context.Context, string) (hail.Endpoint, error) {
		if endpoint.URL == "" {
			return hail.Endpoint{}, hail.ErrNoEndpoint
		}
		return endpoint, nil
	}), cfg)
}
