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
// Chain puts the service's Layers first, such as otelwrit's middleware and
// [Log], then writ.Validate, then a transaction of the service's
// Transactor. In ward that is a [Unit], whose [Unit.Commit] runs the rest
// in one transaction and stages the events the handler raised before it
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
	"log/slog"

	"github.com/luminyra/dove"
	"github.com/luminyra/writ"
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

// Unit runs units of work: transactions of a Transactor whose domain events
// are staged, as the messages of a Mapper, through a Publisher that stages
// in the transaction of the context. It is safe for concurrent use.
type Unit struct {
	db        Transactor
	publisher dove.Publisher
	mapper    Mapper
}

// NewUnit runs units in transactions of db, and stages the messages that
// mapper makes of their events through publisher, which must stage in the
// transaction of the publishing context, as the TxPublisher of a dove
// outbox does.
func NewUnit(db Transactor, publisher dove.Publisher, mapper Mapper) *Unit {
	if db == nil || publisher == nil || mapper == nil {
		panic("usecase: a unit needs a transactor, a publisher and a mapper")
	}
	return &Unit{db: db, publisher: publisher, mapper: mapper}
}

// unitKey marks a context inside a unit, whose collector takes the events.
type unitKey struct{}

// Tx runs fn in a unit: in a transaction, at the end of which the events
// raised in it are staged. A call inside a unit joins it, and its events
// are staged with the unit's. When fn fails, the transaction rolls back
// with the events.
func (u *Unit) Tx(ctx context.Context, fn func(context.Context) error) error {
	if ctx.Value(unitKey{}) != nil {
		return u.db.Tx(ctx, fn)
	}
	return u.db.Tx(ctx, func(ctx context.Context) error {
		// A retried transaction starts with no events.
		var c writ.Collector
		ctx = writ.Collect(context.WithValue(ctx, unitKey{}, true), &c)
		if err := fn(ctx); err != nil {
			return err
		}
		return u.stage(ctx, c.Take())
	})
}

// Raise stages the events of a change made in the transaction of ctx: at
// the end of the unit in ctx, or at once outside one. Outside a unit, it
// returns the error of mapping or staging them, which should fail the
// change.
func (u *Unit) Raise(ctx context.Context, events ...writ.Event) error {
	if ctx.Value(unitKey{}) != nil {
		writ.Raise(ctx, events...)
		return nil
	}
	return u.stage(ctx, events)
}

// stage maps events and stages their messages in one publication, which
// takes the publisher's locks in one order.
func (u *Unit) stage(ctx context.Context, events []writ.Event) error {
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

// Commit returns the layer that runs each call of a command in a unit, so
// that its writes and their events commit together: writ.Transaction over
// the unit.
func (u *Unit) Commit() writ.Middleware { return writ.Transaction(u) }

// Chain returns the layers of a command of a service: the service's own
// layers, outermost first, then writ.Validate, then writ.Transaction over
// tx, which is the unit's Commit when tx is a *Unit. A nil tx leaves the
// command to the transactions its repositories run.
func Chain(layers []writ.Layer, tx Transactor) []writ.Layer {
	chain := make([]writ.Layer, 0, len(layers)+2)
	chain = append(chain, layers...)
	chain = append(chain, writ.Validate())
	if tx != nil {
		chain = append(chain, writ.Transaction(tx))
	}
	return chain
}

// Log returns writ.Log's layer with a refusal told apart from a failure:
// a call that fails with an error to which status gives a 4xx status, as
// the transport would answer it, is logged at info rather than at error.
// The caller still gets the error as it was.
func Log(logger *slog.Logger, status func(error) int) writ.Middleware {
	log := writ.Log(logger)
	return func(ctx context.Context, call writ.Call, next func(context.Context) error) error {
		var original error
		err := log(ctx, call, func(ctx context.Context) error {
			original = next(ctx)
			if original != nil {
				if code := status(original); code >= 400 && code < 500 {
					return refusal{original, code}
				}
			}
			return original
		})
		if err != nil {
			return original
		}
		return nil
	}
}

// refusal gives an error the status writ.Log reads.
type refusal struct {
	err    error
	status int
}

func (r refusal) Error() string   { return r.err.Error() }
func (r refusal) Unwrap() error   { return r.err }
func (r refusal) HTTPStatus() int { return r.status }
