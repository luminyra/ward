package beacon

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/luminyra/cask"
	"github.com/luminyra/dove"
)

// redemptionTopic names the staged confirmations.
const redemptionTopic = "ward.invitation.redeemed"

// redemption is a use that a committed account owes Beacon a confirmation of.
type redemption struct {
	AppID         string `json:"appId"`
	ReservationID string `json:"reservationId"`
	UserID        string `json:"userId"`
}

// Invitations implements admission.Invitations: it reserves and releases with
// Client, and stages confirmations in an outbox, whose relay publishes them to
// Confirmations.
type Invitations struct {
	*Client
	db     *cask.DB
	outbox dove.Publisher
	wake   func()
}

// NewInvitations stages confirmations with outbox, which must stage in the
// transaction of the publishing context, and calls wake after each commit, so
// that the relay need not wait for its next poll.
func NewInvitations(c *Client, db *cask.DB, outbox dove.Publisher, wake func()) *Invitations {
	return &Invitations{Client: c, db: db, outbox: outbox, wake: wake}
}

// Redeem stages the confirmation in the transaction of ctx.
func (i *Invitations) Redeem(ctx context.Context, appID, reservationID, userID string) error {
	payload, err := json.Marshal(redemption{appID, reservationID, userID})
	if err != nil {
		return err
	}
	if err := i.outbox.Publish(ctx, dove.Message{Topic: redemptionTopic, Payload: payload}); err != nil {
		return err
	}
	i.db.AfterCommit(ctx, func(context.Context) { i.wake() })
	return nil
}

// Confirmations is the publisher of that outbox's relay. What Beacon refuses
// for good is a dead letter; everything else is tried again, a missing or wrong
// key included, as the operator can put that right.
func Confirmations(c *Client) dove.Publisher { return confirmations{c} }

type confirmations struct{ client *Client }

func (p confirmations) Publish(ctx context.Context, msgs ...dove.Message) error {
	for _, m := range msgs {
		var r redemption
		if err := json.Unmarshal(m.Payload, &r); err != nil {
			return dove.Permanent(fmt.Errorf("invitation redemption: %w", err))
		}
		err := p.client.Confirm(ctx, r.AppID, r.ReservationID, r.UserID)
		if err == nil {
			continue
		}
		err = fmt.Errorf("invitation of user %s in app %s not confirmed, the account stays: reservation %s: %w", r.UserID, r.AppID, r.ReservationID, err)
		if errors.Is(err, ErrRefused) {
			return dove.Permanent(err)
		}
		return err
	}
	return nil
}
