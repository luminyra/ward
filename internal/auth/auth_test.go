package auth

import (
	"context"
	"errors"
	"fmt"
	"net"
	"slices"
	"testing"
	"uuid"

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
