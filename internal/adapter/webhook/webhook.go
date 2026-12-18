// Package webhook tells apps' backends of changes to their users, of ended
// sessions and of changed push tokens. A change is staged in the transaction
// that makes it, in a github.com/luminyra/hail queue whose tenants are
// webhooks and whose keys are users, and hail's dispatcher posts it, signed
// as https://www.standardwebhooks.com describes. With NATS, it is also staged
// in a dove outbox, whose relay publishes it.
package webhook

import (
	"context"
	"encoding/json"
	"uuid"

	"github.com/luminyra/dove"
	"github.com/luminyra/ward/event"
	"github.com/luminyra/ward/internal/application/accounts"
	"github.com/luminyra/ward/internal/domain/user"
	"github.com/luminyra/ward/pkg/clock"
)

// Topic is the topic of the messages that stage webhooks.
const Topic = "ward.webhook"

// appHeader names the app a staged message is for, and typeHeader its type
// of event. Publisher turns them into the tenant and type of a hail.Event.
const (
	appHeader  = "ward-app-id"
	typeHeader = "ward-event-type"
)

// subjectOf is what an app sees of a user. A change that leaves it as it was,
// such as of the password, is no news.
func subjectOf(u *user.User) event.User {
	return event.User{
		UserID: u.ID().String(), Email: u.Email().String(), EmailVerified: u.EmailVerified(),
		Username: u.Username(), Phone: u.Phone(), PhoneVerified: u.PhoneVerified(),
		DisplayName: u.DisplayName(), Disabled: !u.CanSignIn(),
	}
}

// Pools finds the apps that share a pool of users.
type Pools interface {
	AppsOfPool(ctx context.Context, poolID uuid.UUID) ([]uuid.UUID, error)
}

// Users is a user.Repository that stages a webhook for every change made
// through it, to each app of the user's pool, in the transaction of the
// change. An app with no webhook then is told nothing, but on NATS. The news of one user
// arrives at an app in the order it happened. Users removed with their app
// are not told of.
type Users struct {
	user.Repository
	pools     Pools
	tx        accounts.Transactor
	publisher dove.Publisher
	clock     clock.Clock
	machines  OwnedMachines
}

// OwnedMachines deletes the machines a user owns, telling of each, as
// *Machines does.
type OwnedMachines interface {
	DeleteOwnedBy(ctx context.Context, userID uuid.UUID) error
}

// WithMachines returns r deleting, with each user, the machines they own
// through m, so that their apps hear of each.
func (r *Users) WithMachines(m OwnedMachines) *Users {
	r.machines = m
	return r
}

// NewUsers watches repo. tx runs the transactions repo joins, and publisher
// must stage in the transaction of the publishing context.
func NewUsers(repo user.Repository, pools Pools, tx accounts.Transactor, publisher dove.Publisher, clk clock.Clock) *Users {
	return &Users{Repository: repo, pools: pools, tx: tx, publisher: publisher, clock: clk}
}

func (r *Users) Add(ctx context.Context, u *user.User) error {
	return r.tx.Tx(ctx, func(ctx context.Context) error {
		if err := r.Repository.Add(ctx, u); err != nil {
			return err
		}
		return r.stage(ctx, event.UserCreated, u.PoolID(), subjectOf(u))
	})
}

func (r *Users) Update(ctx context.Context, id uuid.UUID, fn func(*user.User) error) error {
	return r.tx.Tx(ctx, func(ctx context.Context) error {
		var poolID uuid.UUID
		var before, after event.User
		err := r.Repository.Update(ctx, id, func(u *user.User) error {
			poolID, before = u.PoolID(), subjectOf(u)
			if err := fn(u); err != nil {
				return err
			}
			after = subjectOf(u)
			return nil
		})
		if err != nil || before == after {
			return err
		}
		return r.stage(ctx, event.UserUpdated, poolID, after)
	})
}

func (r *Users) Delete(ctx context.Context, id uuid.UUID) error {
	return r.tx.Tx(ctx, func(ctx context.Context) error {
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
		return r.stage(ctx, event.UserDeleted, u.PoolID(), subjectOf(u))
	})
}

func (r *Users) stage(ctx context.Context, kind event.Type, poolID uuid.UUID, who event.User) error {
	apps, err := r.pools.AppsOfPool(ctx, poolID)
	if err != nil {
		return err
	}
	now := r.clock.Now().UTC()
	msgs := make([]dove.Message, len(apps))
	for i, appID := range apps {
		body, err := json.Marshal(event.Message[event.UserData]{
			Type: kind, Timestamp: now, Data: event.UserData{AppID: appID.String(), User: who},
		})
		if err != nil {
			return err
		}
		msgs[i] = dove.Message{
			Topic: Topic, Key: who.UserID, Payload: body,
			Headers: map[string]string{appHeader: appID.String(), typeHeader: string(kind)},
		}
	}
	return r.publisher.Publish(ctx, msgs...)
}
