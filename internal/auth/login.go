package auth

import (
	"context"
	"crypto/subtle"
	"errors"
	"strings"
	"time"
	"uuid"

	"github.com/luminyra/cask"
	wardv1 "github.com/luminyra/ward/api/ward/v1"
	"github.com/luminyra/ward/internal/secret"
	"github.com/luminyra/ward/internal/store"
)

func (s *Service) Login(ctx context.Context, request *wardv1.LoginRequest) (*wardv1.Tokens, error) {
	noStore(ctx)
	if !s.limiter.Allow() {
		return nil, rateLimited
	}
	now := s.now()
	tenant, err := s.store.TenantBySlug(ctx, request.GetTenant())
	if errors.Is(err, cask.ErrNotFound) {
		// Unknown tenants have no tenant ID for the lockout and audit keys.
		if _, _, err := s.passwords.Verify(ctx, request.GetPassword(), ""); err != nil {
			return nil, errOperation
		}
		return nil, invalidCredentials
	}
	if err != nil {
		return nil, errOperation
	}
	key := tenant.ID.String() + ":" + strings.ToLower(request.GetEmail())
	failure, err := s.store.LoginFailure.Get(ctx, key)
	if err != nil && !errors.Is(err, cask.ErrNotFound) {
		return nil, errOperation
	}
	if failure.LockedUntil != nil && now.Before(*failure.LockedUntil) {
		return nil, loginLocked
	}
	user, err := s.store.UserByEmail(ctx, tenant.ID, request.GetEmail())
	if err != nil && !errors.Is(err, cask.ErrNotFound) {
		return nil, errOperation
	}
	matched, rehash, err := s.passwords.Verify(ctx, request.GetPassword(), user.PasswordHash)
	if err != nil {
		return nil, errOperation
	}
	if !matched {
		if err := s.loginFailure(ctx, tenant.ID, user.ID, key, now); err != nil {
			return nil, errOperation
		}
		return nil, invalidCredentials
	}
	return s.loginSuccess(ctx, request.GetPassword(), tenant, user, key, now, rehash)
}

func (s *Service) loginFailure(ctx context.Context, tenantID, userID uuid.UUID, key string, now time.Time) error {
	return s.store.DB.Tx(ctx, func(ctx context.Context) error {
		locked, err := s.store.RecordLoginFailure(ctx, key, now, s.config.LockoutThreshold, s.config.LockoutWindow, s.config.LockoutDuration)
		if err != nil {
			return err
		}
		event := store.AuditEvent{
			TenantID: &tenantID, ActorKind: "system", Action: "login.failed",
			TargetKind: "user", Outcome: "failure", IP: requestIP(ctx),
		}
		if userID != (uuid.UUID{}) {
			event.TargetID = &userID
		}
		if err := s.record(ctx, event); err != nil {
			return err
		}
		if locked {
			event.Action = "login.locked"
			return s.record(ctx, event)
		}
		return nil
	})
}

func (s *Service) loginSuccess(ctx context.Context, password string, tenant store.Tenant, verified store.User, key string, now time.Time, rehash bool) (*wardv1.Tokens, error) {
	var tokens *wardv1.Tokens
	var denial error
	err := s.store.DB.Tx(ctx, func(ctx context.Context) error {
		tenant, err := s.store.LockTenant(ctx, tenant.ID)
		if err != nil {
			return err
		}
		user, err := s.store.LockUser(ctx, tenant.ID, verified.ID)
		if errors.Is(err, cask.ErrNotFound) {
			denial = invalidCredentials
			return nil
		}
		if err != nil {
			return err
		}
		if subtle.ConstantTimeCompare([]byte(verified.PasswordHash), []byte(user.PasswordHash)) != 1 {
			denial = invalidCredentials
			return nil
		}
		if err := s.store.LoginFailure.Delete(ctx, key); err != nil && !errors.Is(err, cask.ErrNotFound) {
			return err
		}
		if denial = accountState(tenant, user); denial != nil {
			return nil
		}
		if rehash {
			user.PasswordHash, err = s.passwords.Hash(ctx, password)
			if err != nil {
				return err
			}
			if err := s.store.Users.Update(ctx, &user, &user.PasswordHash); err != nil {
				return err
			}
		}

		session := store.Session{
			ID: uuid.NewV7(), TenantID: tenant.ID, UserID: user.ID, LastUsedAt: now,
			IdleExpiresAt: now.Add(s.config.SessionIdle), ExpiresAt: now.Add(s.config.SessionMax),
			IP: requestIP(ctx), UserAgent: requestAgent(ctx),
		}
		if err := s.store.Sessions.Insert(ctx, &session); err != nil {
			return err
		}
		refresh := secret.NewRefreshToken()
		hash := secret.Digest(refresh)
		record := store.RefreshToken{Hash: hash[:], SessionID: session.ID}
		if err := s.store.Refresh.Insert(ctx, &record); err != nil {
			return err
		}
		event := sessionEvent(ctx, session, "login.succeeded")
		event.ActorKind, event.ActorID = "user", &user.ID
		if err := s.record(ctx, event); err != nil {
			return err
		}
		tokens, err = s.issue(ctx, user, session.ID, refresh)
		return err
	})
	return authResult(tokens, denial, err)
}

func authResult(tokens *wardv1.Tokens, denial, err error) (*wardv1.Tokens, error) {
	if errors.Is(err, scopeLimit) {
		return nil, scopeLimit
	}
	if err != nil {
		return nil, errOperation
	}
	return tokens, denial
}
