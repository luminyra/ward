package ward

import (
	"context"

	"github.com/luminyra/dove"
	"github.com/luminyra/dove/envelope"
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
	// AppID is the app that the receiver serves. An event of any other fails
	// with event.ErrMalformed, so that it is logged and dropped. Empty takes
	// the events of every app.
	AppID string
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
	// ReportCreated is told of a user whom another reported, and
	// ReportSettled once of all reports that had its CaseID, when the operator
	// closed them: tell who made them.
	ReportCreated func(ctx context.Context, m event.Message[event.ReportData]) error
	ReportSettled func(ctx context.Context, m event.Message[event.ReportSettledData]) error
	// App is told of an app that was deleted: delete what is kept of it and of
	// all its users and machines, who get no events of their own. It comes over
	// NATS and from a webhook of ward's configuration, as an app's own webhooks
	// went with it.
	App func(ctx context.Context, m event.Message[event.AppData]) error
}

// Handle gives the event of body, whose ID is id, to the function of its
// type. A body that is not an event fails with an error matching
// event.ErrMalformed.
func (e Events) Handle(ctx context.Context, id string, body []byte) error {
	t, err := event.TypeOf(body)
	if err != nil {
		return err
	}
	if err := envelope.ForApp(body, e.AppID); err != nil {
		return err
	}
	switch t {
	case event.UserCreated, event.UserUpdated, event.UserDeleted:
		return envelope.Deliver(ctx, id, body, e.User)
	case event.SessionEnded:
		return envelope.Deliver(ctx, id, body, e.SessionEnded)
	case event.SessionPushTokensChanged:
		return envelope.Deliver(ctx, id, body, e.PushTokensChanged)
	case event.MachineCreated, event.MachineUpdated, event.MachineDeleted:
		return envelope.Deliver(ctx, id, body, e.Machine)
	case event.ReportCreated:
		return envelope.Deliver(ctx, id, body, e.ReportCreated)
	case event.ReportSettled:
		return envelope.Deliver(ctx, id, body, e.ReportSettled)
	case event.AppDeleted:
		return envelope.Deliver(ctx, id, body, e.App)
	}
	return nil
}

// Dove returns a dove handler of the events ward publishes to NATS, whose
// message ID is the event's ID. A body that is not an event can never be
// handled, so its error is marked dove.Permanent.
func (e Events) Dove() dove.Handler { return dove.EventHandler(e.Handle, event.ErrMalformed) }

// NewConsumer returns a consumer that gives the events of src to e, such as
// a subscription of dove/nats to Subjects("", app). Start it, or run it with srv.
func NewConsumer(src dove.Source, e Events, cfg dove.ConsumerConfig) *dove.Consumer {
	return dove.NewConsumer(src, e.Dove(), cfg)
}

// Subjects returns the NATS subject filter of every event that ward
// publishes of app under prefix, its nats.subject_prefix: such as
// ward.events.<app>.>. An empty prefix means event.DefaultSubjectPrefix, and
// an empty app takes every app's. event.Filter takes some types alone.
func Subjects(prefix, app string) string { return event.Subjects(prefix, app) }
