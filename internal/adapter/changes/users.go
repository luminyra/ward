// Package changes wraps the repositories whose changes other services hear
// of: users, their sessions and push tokens, machines, reports of users, and apps that are deleted. Each raises the
// domain event of every change made through it, with the Unit's Raise, in
// the transaction of the change, so that the event is staged with the
// change or not at all. Which messages an event becomes, and where they
// go, is the Unit's mapper's business, webhook.Mapper's in ward.
package changes

import (
	"context"
	"uuid"

	"github.com/luminyra/ward/internal/domain/user"
	"github.com/luminyra/ward/pkg/clock"
	"github.com/luminyra/writ"
)

// Unit runs transactions and raises domain events in them, as a
// *usecase.Unit does.
type Unit interface {
	// Tx runs fn in a transaction that the repositories join, at the end
	// of which the events raised in it are staged.
	Tx(ctx context.Context, fn func(context.Context) error) error
	// Raise stages events in the transaction of ctx.
	Raise(ctx context.Context, events ...writ.Event) error
}

// Users is a user.Repository that raises a user.Changed for every change
// made through it that the user's Snapshot shows. Users removed with their
// app raise nothing: the app's own event, of [Apps], tells of them all.
type Users struct {
	user.Repository
	unit     Unit
	clock    clock.Clock
	machines OwnedMachines
}

// OwnedMachines deletes the machines a user owns, raising the event of
// each, as *Machines does.
type OwnedMachines interface {
	DeleteOwnedBy(ctx context.Context, userID uuid.UUID) error
}

// NewUsers watches repo, whose transactions unit runs.
func NewUsers(repo user.Repository, unit Unit, clk clock.Clock) *Users {
	return &Users{Repository: repo, unit: unit, clock: clk}
}

// WithMachines returns r deleting, with each user, the machines they own
// through m, so that their apps hear of each.
func (r *Users) WithMachines(m OwnedMachines) *Users {
	r.machines = m
	return r
}

func (r *Users) Add(ctx context.Context, u *user.User) error {
	return r.unit.Tx(ctx, func(ctx context.Context) error {
		if err := r.Repository.Add(ctx, u); err != nil {
			return err
		}
		return r.unit.Raise(ctx, u.Changed(user.CreatedEvent, r.clock.Now()))
	})
}

func (r *Users) Update(ctx context.Context, id uuid.UUID, fn func(*user.User) error) error {
	return r.unit.Tx(ctx, func(ctx context.Context) error {
		var changed *user.Changed
		err := r.Repository.Update(ctx, id, func(u *user.User) error {
			before := u.Snapshot()
			if err := fn(u); err != nil {
				return err
			}
			// A retried update starts over.
			changed = nil
			if u.Snapshot() != before {
				changed = u.Changed(user.UpdatedEvent, r.clock.Now())
			}
			return nil
		})
		if err != nil || changed == nil {
			return err
		}
		return r.unit.Raise(ctx, changed)
	})
}

func (r *Users) Delete(ctx context.Context, id uuid.UUID) error {
	return r.unit.Tx(ctx, func(ctx context.Context) error {
		u, err := r.Lock(ctx, id)
		if err != nil {
			return err
		}
		if r.machines != nil {
			if err := r.machines.DeleteOwnedBy(ctx, id); err != nil {
				return err
			}
		}
		if err := r.Repository.Delete(ctx, id); err != nil {
			return err
		}
		return r.unit.Raise(ctx, u.Changed(user.DeletedEvent, r.clock.Now()))
	})
}
