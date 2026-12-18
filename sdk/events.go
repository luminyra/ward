package ward

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/luminyra/dove"
	"github.com/luminyra/ward/event"
)

// Events are the functions told of what ward sends, by webhook or over NATS:
// Webhook takes them for the one, Dove and NewConsumer for the other.
//
// A function that returns an error makes ward, or the broker, send the event
// again later. The same event may arrive twice, and by both ways when an app
// takes both, always with the same ID: drop one already handled. A nil
// function drops its events, and so are types ward adds later.
type Events struct {
	// User is told of a user created, updated or deleted, as the event's
	// Type says.
	User func(ctx context.Context, m event.Message[event.UserData]) error
	// SessionEnded is told of a session that can no longer be used: close
	// its connections and stop pushing to its device.
	SessionEnded func(ctx context.Context, m event.Message[event.SessionData]) error
	// PushTokensChanged is told of an open session whose push tokens changed:
	// drop what is cached of the user's.
	PushTokensChanged func(ctx context.Context, m event.Message[event.PushTokensData]) error
	// Machine is told of a machine created, updated, disabled or enabled, or
	// deleted, as the event's Type says: drop what is cached of a disabled
	// or deleted one, such as its membership of a conversation.
	Machine func(ctx context.Context, m event.Message[event.MachineData]) error
}

// Handle gives the event of body, whose ID is id, to the function of its
// type. A body that is not an event is an error.
func (e Events) Handle(ctx context.Context, id string, body []byte) error {
	var head struct {
		Type event.Type `json:"type"`
	}
	if err := json.Unmarshal(body, &head); err != nil {
		return fmt.Errorf("ward: event body: %w", err)
	}
	switch head.Type {
	case event.UserCreated, event.UserUpdated, event.UserDeleted:
		return deliver(ctx, id, body, e.User)
	case event.SessionEnded:
		return deliver(ctx, id, body, e.SessionEnded)
	case event.SessionPushTokensChanged:
		return deliver(ctx, id, body, e.PushTokensChanged)
	case event.MachineCreated, event.MachineUpdated, event.MachineDeleted:
		return deliver(ctx, id, body, e.Machine)
	}
	return nil
}

func deliver[D any](ctx context.Context, id string, body []byte, fn func(context.Context, event.Message[D]) error) error {
	if fn == nil {
		return nil
	}
	var m event.Message[D]
	if err := json.Unmarshal(body, &m); err != nil {
		return fmt.Errorf("ward: event body: %w", err)
	}
	m.ID = id
	return fn(ctx, m)
}

// Dove returns a dove handler of the events ward publishes to NATS, whose
// message ID is the event's ID. A body that is not an event can never be
// handled, so its error is marked dove.Permanent.
func (e Events) Dove() dove.Handler {
	return func(ctx context.Context, m dove.Message) error {
		var probe json.RawMessage
		if json.Unmarshal(m.Payload, &probe) != nil {
			return dove.Permanent(fmt.Errorf("ward: event body is not JSON"))
		}
		return e.Handle(ctx, m.ID, m.Payload)
	}
}

// NewConsumer returns a consumer that gives the events of src to e, such as
// a subscription of dove/nats to Subjects(""). Start it, or run it with srv.
func NewConsumer(src dove.Source, e Events, cfg dove.ConsumerConfig) *dove.Consumer {
	return dove.NewConsumer(src, e.Dove(), cfg)
}

// Subjects returns the NATS subject filter of every event that ward
// publishes under prefix, its nats.subject_prefix: prefix and ".>". An empty
// prefix means event.DefaultSubjectPrefix, ward.events. Subscribe to
// event.Subject(prefix, t) for one type alone.
func Subjects(prefix string) string {
	if prefix == "" {
		prefix = event.DefaultSubjectPrefix
	}
	return prefix + ".>"
}
