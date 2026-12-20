// Package usecase is what ward's use cases share on top of
// github.com/luminyra/writ: the unit of work that stages a change's domain
// events in the change's transaction, and the layers every command runs
// in.
//
// # Commands
//
// A use case that changes state is a writ command in a file of its own: an
// input, which validates itself when it can do so before any I/O, and a
// handler. A service builds its commands once, each in the same layers,
// outermost first:
//
//	writ.NewCommand("machines.CreateMachine", createMachine{s}, usecase.Chain(s.Layers, s.Tx)...)
//
// Chain puts the service's Layers first, such as otelwrit's middleware
// and writ.Log with [Refused], then writ.Validate, then a transaction of
// the service's Transactor. In ward that is a [Unit], whose [Unit.Commit]
// runs the rest in one transaction, writsql.CommitTo's, and stages the
// events the handler raised, through the unit's writsql.Sink, before it
// commits. A transaction that fails to serialize runs the handler again,
// so a handler reads what it changes inside the call.
//
// # Events
//
// Repositories raise a domain event for each change that other services
// hear of, with [Unit.Raise]. Inside a unit, the events wait for its end
// and are staged together, in the order they were raised, through the
// unit's publisher, in its transaction: the change and its events commit
// or roll back together. Outside one, Raise stages them at once, in the
// transaction of the context. Either way, the [Mapper] decides which
// messages an event becomes.
package usecase

import (
	"context"

	"github.com/luminyra/cask"
	"github.com/luminyra/dove"
	"github.com/luminyra/writ"
	"github.com/luminyra/writ/writsql"
)

// Transactor runs fn in a transaction that the repositories join through
// the context, joining one that ctx already carries. *cask.DB implements
// it.
type Transactor interface {
	Tx(ctx context.Context, fn func(context.Context) error) error
}

// Mapper turns a domain event into the messages that announce it. It runs
// in the transaction of the change, and again when the transaction is
// retried, so it may read in that transaction but must change nothing. It
// returns no message for an event that stays inside ward.
type Mapper func(ctx context.Context, e writ.Event) ([]dove.Message, error)

// Unit runs units of work: transactions whose domain events are staged, as
// the messages of a Mapper, through a Publisher that stages in the
// transaction of the context. On a *cask.DB, a unit is
// writsql.CommitTo's layer with the unit's [Unit.Sink]. It is safe for
// concurrent use.
type Unit struct {
	db        Transactor
	publisher dove.Publisher
	mapper    Mapper
	commit    writ.Middleware
}

// NewUnit runs units in transactions of db, and stages the messages that
// mapper makes of their events through publisher, which must stage in the
// transaction of the publishing context, as the TxPublisher of a dove
// outbox does. With a *cask.DB, the units are writsql.CommitTo's; any
// other Transactor, such as a test's, gets a layer that collects the
// events the same way.
func NewUnit(db Transactor, publisher dove.Publisher, mapper Mapper) *Unit {
	if db == nil || publisher == nil || mapper == nil {
		panic("usecase: a unit needs a transactor, a publisher and a mapper")
	}
	u := &Unit{db: db, publisher: publisher, mapper: mapper}
	if cdb, ok := db.(*cask.DB); ok {
		u.commit = writsql.CommitTo(cdb, u.Sink())
	} else {
		u.commit = commitTo(db, u.Sink())
	}
	return u
}

// commitTo is writsql.CommitTo for a Transactor that is no *cask.DB.
func commitTo(db Transactor, sink writsql.Sink) writ.Middleware {
	return func(ctx context.Context, _ writ.Call, next func(context.Context) error) error {
		return db.Tx(ctx, func(ctx context.Context) error {
			// A retried transaction starts with no events.
			var c writ.Collector
			if err := next(writ.Collect(ctx, &c)); err != nil {
				return err
			}
			return sink(ctx, c.Take())
		})
	}
}

// unitCall names the units that Tx runs outside a command.
var unitCall = writ.Call{Operation: "usecase.Unit", Kind: writ.CommandKind}

// Tx runs fn in a unit: in a transaction, at the end of which the events
// raised in it are staged. A call inside a unit, or inside any layer that
// collects events, joins it, and its events are staged with the unit's.
// When fn fails, the transaction rolls back with the events.
func (u *Unit) Tx(ctx context.Context, fn func(context.Context) error) error {
	if writ.Collecting(ctx) {
		return u.db.Tx(ctx, fn)
	}
	return u.commit(ctx, unitCall, fn)
}

// Raise stages the events of a change made in the transaction of ctx: at
// the end of the unit in ctx, or at once outside one. Outside a unit, it
// returns the error of mapping or staging them, which should fail the
// change.
func (u *Unit) Raise(ctx context.Context, events ...writ.Event) error {
	if writ.Collecting(ctx) {
		writ.Raise(ctx, events...)
		return nil
	}
	return u.Sink()(ctx, events)
}

// Sink returns the writsql.Sink that maps events and stages their messages
// in one publication, which takes the publisher's locks in one order.
func (u *Unit) Sink() writsql.Sink {
	return func(ctx context.Context, events []writ.Event) error {
		var msgs []dove.Message
		for _, e := range events {
			m, err := u.mapper(ctx, e)
			if err != nil {
				return err
			}
			msgs = append(msgs, m...)
		}
		if len(msgs) == 0 {
			return nil
		}
		return u.publisher.Publish(ctx, msgs...)
	}
}

// Commit returns the layer that runs each call of a command in a unit, so
// that its writes and their events commit together.
func (u *Unit) Commit() writ.Middleware { return u.commit }

// Chain returns the layers of a command of a service: the service's own
// layers, outermost first, then writ.Validate, then the unit's Commit when
// tx is a *Unit, or writ.Transaction over any other tx. A nil tx leaves
// the command to the transactions its repositories run.
func Chain(layers []writ.Layer, tx Transactor) []writ.Layer {
	chain := make([]writ.Layer, 0, len(layers)+2)
	chain = append(chain, layers...)
	chain = append(chain, writ.Validate())
	switch tx := tx.(type) {
	case nil:
	case *Unit:
		chain = append(chain, tx.Commit())
	default:
		chain = append(chain, writ.Transaction(tx))
	}
	return chain
}

// Refused returns the writ.RefusedWhen function that makes writ.Log log a
// call at info rather than at error when status, the status the transport
// answers its error with, is in the 4xx range.
func Refused(status func(error) int) func(error) bool {
	return func(err error) bool {
		code := status(err)
		return code >= 400 && code < 500
	}
}
