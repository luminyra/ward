package auth

import (
	"context"
	"encoding/json/v2"
	"errors"
	"time"
	"uuid"

	"github.com/luminyra/cask"
	"github.com/luminyra/errs"
	"github.com/luminyra/seal"
	"github.com/luminyra/trans"
	"github.com/luminyra/veto"
	wardv1 "github.com/luminyra/ward/api/ward/v1"
	"github.com/luminyra/ward/internal/secret"
	"github.com/luminyra/ward/internal/store"
	"google.golang.org/protobuf/types/known/emptypb"
	"google.golang.org/protobuf/types/known/timestamppb"
)

var notFound = errs.New("ward: account or session missing", trans.Status(trans.NotFound), errs.Public.Attr("Not found."))

// Me serves operations on the calling user and their own sessions.
type Me struct {
	wardv1.UnimplementedMeServiceServer
	auth *Service
}

func NewMe(auth *Service) *Me { return &Me{auth: auth} }

func meIdentity(ctx context.Context) (tenant, user uuid.UUID, claims *seal.Claims, err error) {
	claims, ok := seal.FromContext(ctx)
	if !ok {
		return tenant, user, nil, invalidCredentials
	}
	if string(claims.Raw["kind"]) != `"user"` {
		return tenant, user, nil, notFound
	}
	tenant, tenantErr := uuid.Parse(claims.Tenant)
	user, userErr := uuid.Parse(claims.Subject)
	if tenantErr != nil || userErr != nil {
		return tenant, user, nil, invalidCredentials
	}
	return tenant, user, claims, nil
}

func (m *Me) GetMe(ctx context.Context, _ *wardv1.GetMeRequest) (*wardv1.User, error) {
	tenantID, userID, _, err := meIdentity(ctx)
	if err != nil {
		return nil, err
	}
	user, err := m.auth.store.Users.Get(ctx, userID)
	switch {
	case errors.Is(err, cask.ErrNotFound) || err == nil && user.TenantID != tenantID:
		return nil, notFound
	case err != nil:
		return nil, errOperation
	}
	return &wardv1.User{
		Id: user.ID.String(), TenantId: user.TenantID.String(), Email: user.Email, DisplayName: user.DisplayName,
		Status: user.Status, MustChangePassword: user.MustChangePassword, Version: user.Version,
		CreatedAt: timestamppb.New(user.CreatedAt), UpdatedAt: timestamppb.New(user.UpdatedAt),
	}, nil
}

func (m *Me) ChangePassword(ctx context.Context, request *wardv1.ChangePasswordRequest) (*emptypb.Empty, error) {
	tenantID, userID, claims, err := meIdentity(ctx)
	if err != nil {
		return nil, err
	}
	var id string
	if json.Unmarshal(claims.Raw["sid"], &id) != nil {
		return nil, invalidCredentials
	}
	sessionID, err := uuid.Parse(id)
	if err != nil {
		return nil, invalidCredentials
	}
	now := m.auth.now()
	err = m.auth.store.DB.Tx(ctx, func(ctx context.Context) error {
		user, err := m.auth.store.LockUser(ctx, tenantID, userID)
		if err != nil {
			return err
		}
		matched, _, err := m.auth.passwords.Verify(ctx, request.GetCurrentPassword(), user.PasswordHash)
		if err != nil {
			return err
		}
		if !matched {
			return invalidCredentials
		}
		if err := secret.ValidatePassword("new_password", request.GetNewPassword(), user.Email); err != nil {
			return err
		}
		user.PasswordHash, err = m.auth.passwords.Hash(ctx, request.GetNewPassword())
		if err != nil {
			return err
		}
		user.MustChangePassword, user.PasswordChangedAt = false, now
		if err := m.auth.store.Users.Update(ctx, &user, &user.PasswordHash, &user.MustChangePassword, &user.PasswordChangedAt); err != nil {
			return err
		}
		if err := m.auth.store.RevokeUserSessions(ctx, user.ID, &sessionID, now, "password_changed"); err != nil {
			return err
		}
		return m.auth.record(ctx, store.AuditEvent{
			TenantID: &tenantID, ActorKind: "user", ActorID: &userID, Action: "password.changed",
			TargetKind: "user", TargetID: &userID, Outcome: "success", IP: requestIP(ctx),
		})
	})
	if err != nil {
		if errors.Is(err, invalidCredentials) {
			return nil, invalidCredentials
		}
		if _, ok := errors.AsType[*veto.Error](err); ok {
			return nil, err
		}
		if errors.Is(err, cask.ErrNotFound) {
			return nil, notFound
		}
		return nil, errOperation
	}
	return &emptypb.Empty{}, nil
}

func (m *Me) ListMySessions(ctx context.Context, request *wardv1.ListMySessionsRequest) (*wardv1.ListMySessionsResponse, error) {
	tenant, user, _, err := meIdentity(ctx)
	if err != nil {
		return nil, err
	}
	page, err := store.Page(ctx, m.auth.store.Sessions, cask.Args{"tenant_id": tenant, "user_id": user},
		request.Order(), request.GetPageSize(), request.GetPageToken())
	if err != nil {
		return nil, errOperation
	}
	result := &wardv1.ListMySessionsResponse{Sessions: make([]*wardv1.Session, 0, len(page.Items)), NextPageToken: page.Next}
	for _, row := range page.Items {
		result.Sessions = append(result.Sessions, sessionMessage(row))
	}
	return result, nil
}

func sessionMessage(row store.Session) *wardv1.Session {
	result := &wardv1.Session{
		Id: row.ID.String(), TenantId: row.TenantID.String(), UserId: row.UserID.String(), UserAgent: row.UserAgent,
		CreatedAt: timestamppb.New(row.CreatedAt), LastUsedAt: timestamppb.New(row.LastUsedAt),
		IdleExpiresAt: timestamppb.New(row.IdleExpiresAt), ExpiresAt: timestamppb.New(row.ExpiresAt),
	}
	if row.RevokedAt != nil {
		result.RevokedAt = timestamppb.New(*row.RevokedAt)
	}
	if row.RevokeReason != nil {
		result.RevokeReason = *row.RevokeReason
	}
	if row.IP != nil {
		result.Ip = *row.IP
	}
	return result
}

func (m *Me) RevokeMySession(ctx context.Context, request *wardv1.RevokeMySessionRequest) (*emptypb.Empty, error) {
	tenant, user, _, err := meIdentity(ctx)
	if err != nil {
		return nil, err
	}
	id, err := uuid.Parse(request.GetId())
	if err != nil {
		return nil, notFound
	}
	if err := m.auth.store.DB.Tx(ctx, func(ctx context.Context) error {
		session, err := m.auth.store.Sessions.Get(ctx, id)
		if err != nil {
			return err
		}
		if session.TenantID != tenant || session.UserID != user {
			return cask.ErrNotFound
		}
		return m.revokeOwnSession(ctx, session, m.auth.now())
	}); err != nil {
		if errors.Is(err, cask.ErrNotFound) {
			return nil, notFound
		}
		return nil, errOperation
	}
	return &emptypb.Empty{}, nil
}

func (m *Me) revokeOwnSession(ctx context.Context, session store.Session, now time.Time) error {
	changed, err := m.auth.store.RevokeSession(ctx, session.ID, now, "logout")
	if err != nil || !changed {
		return err
	}
	event := sessionEvent(ctx, session, "session.revoked")
	event.ActorKind, event.ActorID = "user", &session.UserID
	return m.auth.record(ctx, event)
}
