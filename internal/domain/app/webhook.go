package app

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"net/netip"
	"net/url"
	"slices"
	"strings"
	"time"
	"uuid"

	"github.com/luminyra/veto"
	"github.com/luminyra/ward/event"
)

// Webhook is a subscription of an app's backend to ward's events: where
// they are posted, which types it takes, and the secrets that sign them. An
// app may have several, such as its own backend and a chat service that
// serves it, each told of the events it asks for, apart from the others.
type Webhook struct {
	id          uuid.UUID
	appID       uuid.UUID
	url         string
	eventTypes  []string
	description string
	enabled     bool
	// secret signs what is sent. previous, until previousUntil, also does,
	// so that a receiver moves to a rotated secret without missing anything.
	secret        string
	previous      string
	previousUntil time.Time
	createdAt     time.Time
	updatedAt     time.Time
}

// WebhookSpec is what the operator says of a webhook.
type WebhookSpec struct {
	// URL is https, or http to a host that only a private network can reach:
	// loopback, a private address, a name without a dot, or one ending in
	// .internal, .local or .svc.
	URL string
	// EventTypes are the types it takes, each a type or a prefix ending in
	// "*", such as session.*; none takes every type.
	EventTypes  []string
	Description string
}

// secretPrefix marks a signing secret, whose bytes follow in base64.
const secretPrefix = "whsec_"

// RotationOverlap is how long a rotated secret still signs, besides the new
// one.
const RotationOverlap = 24 * time.Hour

// MaxWebhooks is how many webhooks an app may have.
const MaxWebhooks = 20

// NewWebhook returns a webhook of the app, with a secret made for it. It is
// sent nothing unless enabled. It reports an invalid spec as a validation
// error.
func NewWebhook(id, appID uuid.UUID, spec WebhookSpec, enabled bool, now time.Time) (*Webhook, error) {
	w := &Webhook{id: id, appID: appID, enabled: enabled, secret: newSecret(), createdAt: now, updatedAt: now}
	if err := w.Update(spec, now); err != nil {
		return nil, err
	}
	return w, nil
}

// RestoreWebhook rebuilds a stored webhook without validating it. Only
// repositories call it.
func RestoreWebhook(id, appID uuid.UUID, spec WebhookSpec, enabled bool, secret, previous string, previousUntil, createdAt, updatedAt time.Time) *Webhook {
	return &Webhook{
		id: id, appID: appID, url: spec.URL, eventTypes: spec.EventTypes, description: spec.Description, enabled: enabled,
		secret: secret, previous: previous, previousUntil: previousUntil, createdAt: createdAt, updatedAt: updatedAt,
	}
}

// Update replaces the URL, event types and description.
func (w *Webhook) Update(spec WebhookSpec, now time.Time) error {
	spec.URL = strings.TrimSpace(spec.URL)
	spec.Description = strings.TrimSpace(spec.Description)
	types := make([]string, 0, len(spec.EventTypes))
	for _, t := range spec.EventTypes {
		if t = strings.TrimSpace(t); t != "" && !slices.Contains(types, t) {
			types = append(types, t)
		}
	}
	err := veto.All(
		veto.Field("url", spec.URL, veto.Required, veto.NewRule("INVALID_URL",
			"must be an https URL, or an http one on a private network", IsEndpointURL)),
		veto.Field("event_types", types, veto.MaxItems[string](20), veto.Items(veto.NewRule("INVALID_EVENT_TYPE",
			"must be an event type, such as session.ended, or a prefix ending in *, such as session.*", ownEventPattern))),
		veto.Field("description", spec.Description, veto.MaxRunes(200)),
	)
	if err != nil {
		return err
	}
	w.url, w.eventTypes, w.description, w.updatedAt = spec.URL, types, spec.Description, now
	return nil
}

// ValidEventPattern reports whether p names an event type ward sends, or a
// prefix of one ending in "*".
func ValidEventPattern(p string) bool {
	return p != "" && slices.ContainsFunc(event.Types, func(t event.Type) bool { return t.Matches(p) })
}

// ownEventPattern reports whether p is a pattern that an app's own webhook can
// ever take something with. The webhook is gone once its app is deleted, so
// app.deleted alone would leave it waiting for nothing.
func ownEventPattern(p string) bool {
	return p != "" && slices.ContainsFunc(event.Types, func(t event.Type) bool { return t != event.AppDeleted && t.Matches(p) })
}

// SetEnabled starts or stops sending. While a webhook is not enabled,
// nothing is queued for it, and what was queued is dropped when its turn
// comes.
func (w *Webhook) SetEnabled(enabled bool, now time.Time) {
	if w.enabled != enabled {
		w.enabled, w.updatedAt = enabled, now
	}
}

// RotateSecret makes a new secret and returns it. The one it replaces still
// signs for RotationOverlap.
func (w *Webhook) RotateSecret(now time.Time) string {
	w.previous, w.previousUntil = w.secret, now.Add(RotationOverlap)
	w.secret, w.updatedAt = newSecret(), now
	return w.secret
}

// Takes reports whether the webhook is sent events of type t now.
func (w *Webhook) Takes(t event.Type) bool { return w.enabled && t.MatchesAny(w.eventTypes) }

// Secrets returns the secrets that sign what is sent at now, newest first.
func (w *Webhook) Secrets(now time.Time) []string {
	if w.previous != "" && now.Before(w.previousUntil) {
		return []string{w.secret, w.previous}
	}
	return []string{w.secret}
}

func (w *Webhook) ID() uuid.UUID        { return w.id }
func (w *Webhook) AppID() uuid.UUID     { return w.appID }
func (w *Webhook) URL() string          { return w.url }
func (w *Webhook) EventTypes() []string { return slices.Clone(w.eventTypes) }
func (w *Webhook) Description() string  { return w.description }
func (w *Webhook) Enabled() bool        { return w.enabled }
func (w *Webhook) Secret() string       { return w.secret }

// PreviousSecret returns the secret that RotateSecret replaced and until
// when it signs, or "" when there is none.
func (w *Webhook) PreviousSecret() (string, time.Time) { return w.previous, w.previousUntil }
func (w *Webhook) CreatedAt() time.Time                { return w.createdAt }
func (w *Webhook) UpdatedAt() time.Time                { return w.updatedAt }

// Spec returns what the operator said of the webhook.
func (w *Webhook) Spec() WebhookSpec {
	return WebhookSpec{URL: w.url, EventTypes: w.EventTypes(), Description: w.description}
}

func newSecret() string {
	var key [32]byte
	rand.Read(key[:])
	return secretPrefix + base64.StdEncoding.EncodeToString(key[:])
}

// WebhookRepository stores webhooks.
type WebhookRepository interface {
	// Add stores a new webhook. It fails with ErrNotFound for an unknown
	// app, and with ErrTooManyWebhooks when the app has as many as it may.
	Add(ctx context.Context, w *Webhook) error
	// Get returns ErrWebhookNotFound when the app has no webhook with the
	// ID.
	Get(ctx context.Context, appID, id uuid.UUID) (*Webhook, error)
	// List returns the app's webhooks, oldest first.
	List(ctx context.Context, appID uuid.UUID) ([]*Webhook, error)
	// Update loads the app's webhook, applies fn, and saves the result in
	// one transaction. It returns ErrWebhookNotFound when the app has no
	// webhook with the ID.
	Update(ctx context.Context, appID, id uuid.UUID, fn func(*Webhook) error) error
	// Delete removes the app's webhook. It returns ErrWebhookNotFound when
	// the app has no webhook with the ID.
	Delete(ctx context.Context, appID, id uuid.UUID) error
}

// IsEndpointURL reports whether ward may send signed requests to raw: an
// https URL, or an http one to a private network, as WebhookSpec describes,
// without credentials or a fragment.
func IsEndpointURL(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || len(raw) > maxLinkLength || u.Opaque != "" || u.User != nil || u.Hostname() == "" || u.Fragment != "" {
		return false
	}
	return u.Scheme == "https" || u.Scheme == "http" && isPrivate(strings.ToLower(u.Hostname()))
}

func isPrivate(host string) bool {
	if ip, err := netip.ParseAddr(host); err == nil {
		return ip.IsLoopback() || ip.IsPrivate()
	}
	name := strings.TrimSuffix(host, ".")
	if !strings.Contains(name, ".") {
		return true
	}
	for _, suffix := range []string{".internal", ".local", ".svc"} {
		if strings.HasSuffix(name, suffix) {
			return true
		}
	}
	return false
}
