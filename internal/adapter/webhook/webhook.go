// Package webhook tells apps' backends of changes to their users, of ended
// sessions, of changed push tokens and of changes to their machines.
// [Mapper] turns ward's domain events into messages on [Topic], and
// [Publisher] stages each in the transaction of the change that raised it,
// in a github.com/luminyra/hail queue whose tenants are webhooks and whose
// keys are users, and hail's dispatcher posts it, signed as
// https://www.standardwebhooks.com describes. With NATS, it is also staged
// in a dove outbox, whose relay publishes it.
package webhook

// Topic is the topic of the messages that stage webhooks.
const Topic = "ward.webhook"

// appHeader names the app a staged message is for, and typeHeader its type
// of event. Publisher turns them into the tenant and type of a hail.Event.
const (
	appHeader  = "ward-app-id"
	typeHeader = "ward-event-type"
)
