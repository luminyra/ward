package auth

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"slices"
	"testing"
	"time"
	"uuid"

	"github.com/luminyra/seal"
	wardv1 "github.com/luminyra/ward/api/ward/v1"
	"github.com/luminyra/ward/internal/store"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/peer"
)

func TestUserToken(t *testing.T) {
	user := store.User{ID: uuid.NewV7(), TenantID: uuid.NewV7()}
	session := uuid.NewV7()
	audience := []string{"api"}
	scopes := []string{"ward.users.write", "orders.read", "ward.me"}
	token, err := userToken(user, session, "ward", scopes, audience)
	if err != nil || token.Subject != user.ID.String() || token.Tenant != user.TenantID.String() ||
		!slices.Equal(token.Audience, audience) || !slices.Equal(token.Scopes, []string{"orders.read", "ward.me", "ward.users.write"}) ||
		token.Extra["kind"] != "user" || token.Extra["client_id"] != "ward" || token.Extra["sid"] != session.String() {
		t.Fatal("user token claims differ from the design")
	}
	user.MustChangePassword = true
	token, err = userToken(user, session, "ward", scopes, audience)
	if err != nil || len(token.Scopes) != 0 {
		t.Fatal("password-change token granted access scopes")
	}
	user.MustChangePassword = false
	scopes = make([]string, 100)
	for i := range scopes {
		scopes[i] = fmt.Sprintf("orders.member_%d", i)
	}
	if _, err := userToken(user, session, "ward", scopes, audience); !errors.Is(err, scopeLimit) {
		t.Fatal("user token exceeded its scope limit")
	}
	if _, err := authResult(nil, nil, scopeLimit); !errors.Is(err, scopeLimit) {
		t.Fatal("the scope limit was not sent to the caller")
	}
}

func TestRequestMetadata(t *testing.T) {
	ctx := peer.NewContext(t.Context(), &peer.Peer{Addr: &net.TCPAddr{IP: net.ParseIP("127.0.0.1")}})
	ctx = metadata.NewIncomingContext(ctx, metadata.Pairs("user-agent", "ward-fixture"))
	if ip := requestIP(ctx); ip == nil || *ip != "127.0.0.1" || requestAgent(ctx) != "ward-fixture" {
		t.Fatal("native session metadata was not read")
	}
	for _, invalid := range []*peer.Peer{
		{Addr: &net.UnixAddr{}},
		{Addr: &net.TCPAddr{IP: net.IP{1}}},
		{},
	} {
		if requestIP(peer.NewContext(context.Background(), invalid)) != nil {
			t.Fatal("invalid peer address became a session IP")
		}
	}
}

func TestMeIdentity(t *testing.T) {
	m := NewMe(nil)
	for _, tt := range []struct {
		ctx context.Context
		err error
	}{
		{t.Context(), invalidCredentials},
		{seal.WithClaims(t.Context(), &seal.Claims{}), notFound},
		{seal.WithClaims(t.Context(), &seal.Claims{Raw: map[string]json.RawMessage{"kind": json.RawMessage(`"user"`)}}), invalidCredentials},
	} {
		if _, err := m.GetMe(tt.ctx, &wardv1.GetMeRequest{}); !errors.Is(err, tt.err) {
			t.Fatal("identity did not fail before reading user data")
		}
		if _, err := m.ChangePassword(tt.ctx, &wardv1.ChangePasswordRequest{}); !errors.Is(err, tt.err) {
			t.Fatal("identity did not fail before changing a password")
		}
		if _, err := m.ListMySessions(tt.ctx, &wardv1.ListMySessionsRequest{}); !errors.Is(err, tt.err) {
			t.Fatal("identity did not fail before listing sessions")
		}
		if _, err := m.RevokeMySession(tt.ctx, &wardv1.RevokeMySessionRequest{}); !errors.Is(err, tt.err) {
			t.Fatal("identity did not fail before revoking a session")
		}
	}
}

func TestSessionMessage(t *testing.T) {
	ip := "127.0.0.1"
	now := time.Now()
	reason := "logout"
	session := sessionMessage(store.Session{IP: &ip, RevokedAt: &now, RevokeReason: &reason})
	if session.GetIp() != ip || session.GetRevokeReason() != reason || !session.GetRevokedAt().AsTime().Equal(now) {
		t.Fatal("session response lost its network or revocation state")
	}
}
