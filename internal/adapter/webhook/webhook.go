// Package webhook tells apps' backends of changes to their users and of
// ended sessions. A change is staged in the transaction that makes it, in a
// github.com/luminyra/hail queue whose tenants are apps and whose keys are
// users, and hail's dispatcher posts it, signed as
// https://www.standardwebhooks.com describes.
package webhook

import (
	"context"
	"encoding/json"
	"time"
	"uuid"

	"github.com/luminyra/dove"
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

// The types of event.
const (
	userCreated = "user.created"
	userUpdated = "user.updated"
	userDeleted = "user.deleted"
)

// event is the body of a webhook. Data holds the user as they are after the
// change, or were before being deleted, so a receiver need only store or
// drop what it is given.
type event struct {
	Type      string    `json:"type"`
	Timestamp time.Time `json:"timestamp"`
	Data      data      `json:"data"`
}

type data struct {
	AppID uuid.UUID `json:"appId"`
	User  subject   `json:"user"`
}

// subject is what an app can see of a user. A change that leaves it as it
// was, such as of the password, is no news.
type subject struct {
	UserID        uuid.UUID `json:"userId"`
	Email         string    `json:"email"`
	EmailVerified bool      `json:"emailVerified"`
	DisplayName   string    `json:"displayName"`
	Disabled      bool      `json:"disabled"`
}

func subjectOf(u *user.User) subject {
	return subject{
		UserID: u.ID(), Email: u.Email().String(), EmailVerified: u.EmailVerified(),
		DisplayName: u.DisplayName(), Disabled: !u.CanSignIn(),
	}
}

// Users is a user.Repository that stages a webhook for every change made
// through it, in the transaction of the change. An app with no webhook then
// is told nothing. The news of one user arrives in the order it happened.
// Users removed with their app are not told of.
type Users struct {
	user.Repository
	tx        accounts.Transactor
	publisher dove.Publisher
	clock     clock.Clock
}

// NewUsers watches repo. tx runs the transactions repo joins, and publisher
// must stage in the transaction of the publishing context.
func NewUsers(repo user.Repository, tx accounts.Transactor, publisher dove.Publisher, clk clock.Clock) *Users {
	return &Users{Repository: repo, tx: tx, publisher: publisher, clock: clk}
}

func (r *Users) Add(ctx context.Context, u *user.User) error {
	return r.tx.Tx(ctx, func(ctx context.Context) error {
		if err := r.Repository.Add(ctx, u); err != nil {
			return err
		}
		return r.stage(ctx, userCreated, u.AppID(), subjectOf(u))
	})
}

func (r *Users) Update(ctx context.Context, id uuid.UUID, fn func(*user.User) error) error {
	return r.tx.Tx(ctx, func(ctx context.Context) error {
		var appID uuid.UUID
		var before, after subject
		err := r.Repository.Update(ctx, id, func(u *user.User) error {
			appID, before = u.AppID(), subjectOf(u)
			if err := fn(u); err != nil {
				return err
			}
			after = subjectOf(u)
			return nil
		})
		if err != nil || before == after {
			return err
		}
		return r.stage(ctx, userUpdated, appID, after)
	})
}

func (r *Users) Delete(ctx context.Context, id uuid.UUID) error {
	return r.tx.Tx(ctx, func(ctx context.Context) error {
		u, err := r.Lock(ctx, id)
		if err != nil {
			return err
		}
		if err := r.Repository.Delete(ctx, id); err != nil {
			return err
		}
		return r.stage(ctx, userDeleted, u.AppID(), subjectOf(u))
	})
}

func (r *Users) stage(ctx context.Context, kind string, appID uuid.UUID, who subject) error {
	body, err := json.Marshal(event{Type: kind, Timestamp: r.clock.Now().UTC(), Data: data{AppID: appID, User: who}})
	if err != nil {
		return err
	}
	return r.publisher.Publish(ctx, dove.Message{
		Topic: Topic, Key: who.UserID.String(), Payload: body,
		Headers: map[string]string{appHeader: appID.String(), typeHeader: kind},
	})
}
