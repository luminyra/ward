package auth

import (
	"context"
	"errors"
	"time"

	"github.com/luminyra/cask"
	wardv1 "github.com/luminyra/ward/api/ward/v1"
	"github.com/luminyra/ward/internal/secret"
	"github.com/luminyra/ward/internal/store"
	"google.golang.org/protobuf/types/known/emptypb"
)

func (s *Service) Refresh(ctx context.Context, request *wardv1.RefreshRequest) (*wardv1.Tokens, error) {
	noStore(ctx)
	if !s.limiter.Allow() {
		return nil, rateLimited
	}
	now := s.now()
	hash := secret.Digest(request.GetRefreshToken())
	var tokens *wardv1.Tokens
	var denial error
	err := s.store.DB.Tx(ctx, func(ctx context.Context) error {
		denial = nil
		lock, err := s.store.LockRefresh(ctx, hash[:])
		if errors.Is(err, cask.ErrNotFound) {
			denial = invalidCredentials
			return nil
		}
		if err != nil {
			return err
		}
		if expired(lock.Session, now) {
			denial = invalidCredentials
			return nil
		}
		if lock.UsedAt != nil {
			denial = invalidCredentials
			return s.revoke(ctx, lock.Session, now, "reuse", "session.reuse_detected")
		}
		tenant, err := s.store.Tenants.Get(ctx, lock.TenantID)
		if err != nil {
			return err
		}
		user, err := s.store.Users.Get(ctx, lock.UserID)
		if err != nil {
			return err
		}
		if denial = accountState(tenant, user); denial != nil {
			// A tenant suspension must allow intact sessions to resume later.
			if errors.Is(denial, tenantSuspended) {
				return nil
			}
			return s.revoke(ctx, lock.Session, now, "user_disabled", "session.revoked")
		}
		refresh, err := s.rotateRefresh(ctx, lock.Session, hash[:], now)
		if err != nil {
			return err
		}
		tokens, err = s.issue(ctx, user, lock.ID, refresh)
		return err
	})
	return authResult(tokens, denial, err)
}

func (s *Service) rotateRefresh(ctx context.Context, session store.Session, hash []byte, now time.Time) (string, error) {
	old := store.RefreshToken{Hash: hash, UsedAt: &now}
	if err := s.store.Refresh.Update(ctx, &old, &old.UsedAt); err != nil {
		return "", err
	}
	refresh := secret.NewRefreshToken()
	digest := secret.Digest(refresh)
	next := store.RefreshToken{Hash: digest[:], SessionID: session.ID}
	if err := s.store.Refresh.Insert(ctx, &next); err != nil {
		return "", err
	}
	session.LastUsedAt = now
	session.IdleExpiresAt = now.Add(s.config.SessionIdle)
	if session.IdleExpiresAt.After(session.ExpiresAt) {
		session.IdleExpiresAt = session.ExpiresAt
	}
	if err := s.store.Sessions.Update(ctx, &session, &session.LastUsedAt, &session.IdleExpiresAt); err != nil {
		return "", err
	}
	return refresh, nil
}

func expired(session store.Session, now time.Time) bool {
	return session.RevokedAt != nil || !now.Before(session.IdleExpiresAt) || !now.Before(session.ExpiresAt)
}

func (s *Service) Logout(ctx context.Context, request *wardv1.LogoutRequest) (*emptypb.Empty, error) {
	noStore(ctx)
	now := s.now()
	hash := secret.Digest(request.GetRefreshToken())
	if err := s.store.DB.Tx(ctx, func(ctx context.Context) error {
		lock, err := s.store.LockRefresh(ctx, hash[:])
		if errors.Is(err, cask.ErrNotFound) {
			return nil
		}
		if err != nil {
			return err
		}
		return s.revoke(ctx, lock.Session, now, "logout", "session.revoked")
	}); err != nil {
		return nil, errOperation
	}
	return &emptypb.Empty{}, nil
}

func (s *Service) revoke(ctx context.Context, session store.Session, now time.Time, reason, action string) error {
	changed, err := s.store.RevokeSession(ctx, session.ID, now, reason)
	if err != nil || !changed {
		return err
	}
	event := sessionEvent(ctx, session, action)
	if reason == "reuse" {
		event.Outcome = "failure"
	}
	return s.record(ctx, event)
}
