package admin

import (
	"context"

	"github.com/luminyra/cask"
	wardv1 "github.com/luminyra/ward/api/ward/v1"
	"github.com/luminyra/ward/internal/store"
	"google.golang.org/protobuf/types/known/emptypb"
	"google.golang.org/protobuf/types/known/timestamppb"
)

type Sessions struct {
	wardv1.UnimplementedSessionServiceServer
	*dependencies
}

func (s *Sessions) ListSessions(ctx context.Context, req *wardv1.ListSessionsRequest) (*wardv1.ListSessionsResponse, error) {
	filter := cask.Args{"tenant_id": validatedID(req.GetTenantId()), "user_id": validatedID(req.GetUserId())}
	page, err := store.Page(ctx, s.store.Sessions, filter, req.Order(), req.GetPageSize(), req.GetPageToken())
	if err != nil {
		return nil, publicError(err)
	}
	out := &wardv1.ListSessionsResponse{Sessions: make([]*wardv1.Session, 0, len(page.Items)), NextPageToken: page.Next}
	for _, row := range page.Items {
		out.Sessions = append(out.Sessions, sessionMessage(row))
	}
	return out, nil
}

func sessionMessage(row store.Session) *wardv1.Session {
	out := &wardv1.Session{
		Id: row.ID.String(), TenantId: row.TenantID.String(), UserId: row.UserID.String(), UserAgent: row.UserAgent,
		CreatedAt: timestamppb.New(row.CreatedAt), LastUsedAt: timestamppb.New(row.LastUsedAt),
		IdleExpiresAt: timestamppb.New(row.IdleExpiresAt), ExpiresAt: timestamppb.New(row.ExpiresAt),
	}
	if row.RevokedAt != nil {
		out.RevokedAt = timestamppb.New(*row.RevokedAt)
	}
	if row.RevokeReason != nil {
		out.RevokeReason = *row.RevokeReason
	}
	if row.IP != nil {
		out.Ip = *row.IP
	}
	return out
}

func (s *Sessions) RevokeSession(ctx context.Context, req *wardv1.RevokeSessionRequest) (*emptypb.Empty, error) {
	tenant, id := validatedID(req.GetTenantId()), validatedID(req.GetId())
	err := s.store.DB.Tx(ctx, func(ctx context.Context) error {
		session, err := s.store.Sessions.Get(ctx, id)
		if err != nil {
			return err
		}
		if session.TenantID != tenant {
			return cask.ErrNotFound
		}
		changed, err := s.store.RevokeSession(ctx, id, s.now(), "admin")
		if err == nil && changed {
			return s.event(ctx, tenant, id, "session.revoked", "session")
		}
		return err
	})
	if err != nil {
		return nil, publicError(err)
	}
	return &emptypb.Empty{}, nil
}

func (s *Sessions) RevokeUserSessions(ctx context.Context, req *wardv1.RevokeUserSessionsRequest) (*emptypb.Empty, error) {
	tenant, user := validatedID(req.GetTenantId()), validatedID(req.GetUserId())
	err := s.store.DB.Tx(ctx, func(ctx context.Context) error {
		if _, err := s.store.LockUser(ctx, tenant, user); err != nil {
			return err
		}
		if err := s.store.RevokeUserSessions(ctx, user, nil, s.now(), "admin"); err != nil {
			return err
		}
		return s.event(ctx, tenant, user, "session.revoked", "user")
	})
	if err != nil {
		return nil, publicError(err)
	}
	return &emptypb.Empty{}, nil
}
