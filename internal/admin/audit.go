package admin

import (
	"context"
	"time"
	"uuid"

	wardv1 "github.com/luminyra/ward/api/ward/v1"
	"github.com/luminyra/ward/internal/store"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/types/known/structpb"
	"google.golang.org/protobuf/types/known/timestamppb"
)

type Audit struct {
	wardv1.UnimplementedAuditServiceServer
	*dependencies
}

func (s *Audit) ListAuditEvents(ctx context.Context, req *wardv1.ListAuditEventsRequest) (*wardv1.ListAuditEventsResponse, error) {
	filter := struct {
		Tenant uuid.UUID  `db:"tenant_id"`
		Actor  *uuid.UUID `db:"actor_id"`
		Action string     `db:"action,omitzero"`
		Since  *time.Time `db:"created_at,gte"`
		Until  *time.Time `db:"created_at,lte"`
	}{Tenant: validatedID(req.GetTenantId()), Action: req.GetAction()}
	if value := req.GetActorId(); value != "" {
		actor := validatedID(value)
		filter.Actor = &actor
	}
	if req.GetSince() != nil {
		since := req.GetSince().AsTime()
		filter.Since = &since
	}
	if req.GetUntil() != nil {
		until := req.GetUntil().AsTime()
		filter.Until = &until
	}
	page, err := store.Page(ctx, s.store.Audit, filter, req.Order(), req.GetPageSize(), req.GetPageToken())
	if err != nil {
		return nil, publicError(err)
	}
	out := &wardv1.ListAuditEventsResponse{Events: make([]*wardv1.AuditEvent, 0, len(page.Items)), NextPageToken: page.Next}
	for _, row := range page.Items {
		item, err := auditMessage(row)
		if err != nil {
			return nil, operationFailed
		}
		out.Events = append(out.Events, item)
	}
	return out, nil
}

func auditMessage(row store.AuditEvent) (*wardv1.AuditEvent, error) {
	out := &wardv1.AuditEvent{
		Id: row.ID.String(), ActorKind: row.ActorKind, Action: row.Action, TargetKind: row.TargetKind,
		Outcome: row.Outcome, CreatedAt: timestamppb.New(row.CreatedAt), Detail: &structpb.Struct{},
	}
	if err := protojson.Unmarshal(row.Detail.V, out.Detail); err != nil {
		return nil, err
	}
	if row.TenantID != nil {
		out.TenantId = row.TenantID.String()
	}
	if row.ActorID != nil {
		out.ActorId = row.ActorID.String()
	}
	if row.TargetID != nil {
		out.TargetId = row.TargetID.String()
	}
	if row.IP != nil {
		out.Ip = *row.IP
	}
	return out, nil
}
