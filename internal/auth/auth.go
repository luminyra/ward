// Package auth implements Ward's user sign-in and session lifecycle.
package auth

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"slices"
	"time"
	"uuid"

	"github.com/luminyra/coll"
	"github.com/luminyra/resil"
	"github.com/luminyra/seal"
	"github.com/luminyra/trans"
	wardv1 "github.com/luminyra/ward/api/ward/v1"
	"github.com/luminyra/ward/internal/config"
	"github.com/luminyra/ward/internal/reasons"
	"github.com/luminyra/ward/internal/secret"
	"github.com/luminyra/ward/internal/store"
	"google.golang.org/grpc"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/peer"
)

var (
	invalidCredentials = reasons.New(trans.Unauthenticated, reasons.InvalidCredentials, "Invalid credentials.", "ward: credentials rejected")
	loginLocked        = reasons.New(trans.ResourceExhausted, reasons.LoginLocked, "Login temporarily locked.", "ward: login temporarily locked")
	rateLimited        = reasons.New(trans.ResourceExhausted, reasons.RateLimited, "Too many requests.", "ward: authentication rate limited")
	tenantSuspended    = reasons.New(trans.PermissionDenied, reasons.TenantSuspended, "Tenant suspended.", "ward: tenant suspended")
	userDisabled       = reasons.New(trans.PermissionDenied, reasons.UserDisabled, "User disabled.", "ward: user disabled")
	scopeLimit         = reasons.New(trans.FailedPrecondition, reasons.ScopeLimitExceeded, "Too many scopes.", "ward: token scope limit exceeded")
	errOperation       = errors.New("ward: authentication operation failed")
)

const maxTokenScopes = 100

// Service shares a limiter with the OAuth token endpoint and a password
// semaphore with the administrator-facing password operations.
type Service struct {
	wardv1.UnimplementedAuthServiceServer
	store     *store.Store
	passwords *secret.Passwords
	limiter   *resil.Limiter
	config    config.Config
	now       func() time.Time
	sign      func(context.Context, seal.Token) (string, error)
	record    func(context.Context, store.AuditEvent) error
}

func New(
	s *store.Store, passwords *secret.Passwords, limiter *resil.Limiter, cfg config.Config, now func() time.Time,
	sign func(context.Context, seal.Token) (string, error), record func(context.Context, store.AuditEvent) error,
) *Service {
	if now == nil {
		now = time.Now
	}
	return &Service{store: s, passwords: passwords, limiter: limiter, config: cfg, now: now, sign: sign, record: record}
}

func noStore(ctx context.Context) {
	_ = grpc.SetHeader(ctx, metadata.Pairs("cache-control", "no-store"))
}

func requestIP(ctx context.Context) *string {
	p, ok := peer.FromContext(ctx)
	if !ok || p.Addr == nil {
		return nil
	}
	address, ok := p.Addr.(*net.TCPAddr)
	if !ok {
		return nil
	}
	ip, ok := netip.AddrFromSlice(address.IP)
	if !ok {
		return nil
	}
	value := ip.Unmap().String()
	return &value
}

func requestAgent(ctx context.Context) string {
	values := metadata.ValueFromIncomingContext(ctx, "user-agent")
	if len(values) == 0 {
		return ""
	}
	return values[0]
}

func accountState(tenant store.Tenant, user store.User) error {
	if tenant.Status != store.Active {
		return tenantSuspended
	}
	if user.Status != store.Active {
		return userDisabled
	}
	return nil
}

func userToken(user store.User, session uuid.UUID, clientID string, scopes, audience []string) (seal.Token, error) {
	if user.MustChangePassword {
		scopes = nil
	} else {
		scopes = coll.Union([]string{"ward.me"}, scopes)
		slices.Sort(scopes)
	}
	if len(scopes) > maxTokenScopes {
		return seal.Token{}, scopeLimit
	}
	return seal.Token{
		Subject: user.ID.String(), Tenant: user.TenantID.String(), Audience: audience, Scopes: scopes,
		Extra: map[string]any{"kind": "user", "client_id": clientID, "sid": session.String()},
	}, nil
}

func (s *Service) issue(ctx context.Context, user store.User, session uuid.UUID, refresh string) (*wardv1.Tokens, error) {
	var scopes []string
	if !user.MustChangePassword {
		var err error
		scopes, err = s.store.UserScopes(ctx, user.TenantID, user.ID)
		if err != nil {
			return nil, err
		}
	}
	token, err := userToken(user, session, s.config.FirstPartyClientID, scopes, s.config.Audience)
	if err != nil {
		return nil, err
	}
	access, err := s.sign(ctx, token)
	if err != nil {
		return nil, err
	}
	return &wardv1.Tokens{
		AccessToken: access, RefreshToken: refresh, ExpiresIn: int32(s.config.AccessTTL / time.Second),
		PasswordChangeRequired: user.MustChangePassword,
	}, nil
}

func sessionEvent(ctx context.Context, session store.Session, action string) store.AuditEvent {
	return store.AuditEvent{
		TenantID: &session.TenantID, ActorKind: "system", Action: action, TargetKind: "session",
		TargetID: &session.ID, Outcome: "success", IP: requestIP(ctx),
	}
}
