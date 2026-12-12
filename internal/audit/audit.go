// Package audit writes Ward audit records and their outbox envelopes.
package audit

import (
	"context"
	"encoding/json/jsontext"
	"errors"
	"time"
	"uuid"

	"github.com/luminyra/cask"
	"github.com/luminyra/codec/json"
	"github.com/luminyra/dove"
	"github.com/luminyra/dove/outbox"
	"github.com/luminyra/seal"
	"github.com/luminyra/ward/internal/store"
)

const Topic = "ward.audit.v1"

var (
	errTransaction = errors.New("ward: audit requires a cask transaction")
	errPersist     = errors.New("ward: audit persistence failed")
)

// Recorder is the shared writer for all audit actions.
type Recorder struct {
	store *store.Store
	box   *outbox.Outbox
}

func New(s *store.Store, box *outbox.Outbox) *Recorder {
	return &Recorder{store: s, box: box}
}

// Record stages the audit row and its message in the caller's transaction.
func (r *Recorder) Record(ctx context.Context, event store.AuditEvent) error {
	tx := r.store.DB.TxOf(ctx)
	if tx == nil {
		return errTransaction
	}
	event.ID = uuid.NewV7()
	// Ward actions have no free-form detail fields. Keep the payload restricted
	// to structured identifiers and outcome metadata.
	event.Detail = cask.JSON[jsontext.Value]{V: jsontext.Value(`{}`)}
	if err := r.store.Audit.Insert(ctx, &event); err != nil {
		return errPersist
	}

	message, err := envelope(ctx, event)
	if err != nil {
		return errPersist
	}
	if err := r.box.Publisher(tx).Publish(ctx, message); err != nil {
		return errPersist
	}
	return nil
}

func envelope(ctx context.Context, event store.AuditEvent) (dove.Message, error) {
	payload := struct {
		ID         uuid.UUID      `json:"id"`
		TenantID   *uuid.UUID     `json:"tenant_id,omitempty"`
		ActorKind  string         `json:"actor_kind"`
		ActorID    *uuid.UUID     `json:"actor_id,omitempty"`
		Action     string         `json:"action"`
		TargetKind string         `json:"target_kind"`
		TargetID   *uuid.UUID     `json:"target_id,omitempty"`
		Outcome    string         `json:"outcome"`
		IP         *string        `json:"ip,omitempty"`
		Detail     jsontext.Value `json:"detail"`
		CreatedAt  time.Time      `json:"created_at"`
	}{
		ID: event.ID, TenantID: event.TenantID, ActorKind: event.ActorKind, ActorID: event.ActorID,
		Action: event.Action, TargetKind: event.TargetKind, TargetID: event.TargetID,
		Outcome: event.Outcome, IP: event.IP, Detail: event.Detail.V, CreatedAt: event.CreatedAt,
	}
	message, err := dove.Encode(json.Codec, Topic, payload)
	if err != nil {
		return dove.Message{}, err
	}
	message.ID = event.ID.String()
	if event.TenantID != nil {
		message.Key = event.TenantID.String()
	}
	message.Headers = map[string]string{"subject": "system"}
	if claims, ok := seal.FromContext(ctx); ok {
		message.Headers["subject"] = claims.Subject
		message.Headers["tenant"] = claims.Tenant
	}
	return message, nil
}
