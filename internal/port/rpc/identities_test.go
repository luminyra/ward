package rpc

import (
	"context"
	"errors"
	"testing"
	"time"
	"uuid"

	accountv1 "github.com/luminyra/ward/api/gen/go/ward/account/v1"
	appv1 "github.com/luminyra/ward/api/gen/go/ward/app/v1"
	"github.com/luminyra/ward/internal/domain/app"
	"github.com/luminyra/ward/internal/domain/identity"
	"github.com/luminyra/ward/internal/domain/session"
)

var anIdentity = &identity.Identity{
	ID: uuid.MustParse("01890000-0000-7000-8000-000000000003"), Provider: "google", Issuer: "https://accounts.google.com",
	Subject: "sub", Email: "ada@example.test", CreatedAt: time.Unix(30, 0),
}

func (o ownAccount) ListIdentities(_ context.Context, who session.Identity) ([]*identity.Identity, error) {
	return []*identity.Identity{anIdentity}, o.record("ListIdentities", who)
}

func (o ownAccount) RemoveIdentity(_ context.Context, who session.Identity, identityID, password string) error {
	return o.record("RemoveIdentity", who, identityID, password)
}

func (r appsSpy) SetIdentityProvider(_ context.Context, id uuid.UUID, p app.Provider) (*app.App, error) {
	a := app.Restore(shop.ID(), shop.Name(), nil, app.EmailLinks{}, time.Now())
	if err := a.SetProvider(p); err != nil {
		return nil, err
	}
	return a, r.record("SetIdentityProvider", id, p)
}

func (r appsSpy) RemoveIdentityProvider(_ context.Context, id uuid.UUID, providerID string) (*app.App, error) {
	a := app.Restore(shop.ID(), shop.Name(), nil, app.EmailLinks{}, time.Now())
	return a, r.record("RemoveIdentityProvider", id, providerID)
}

func TestAccountServerManagesIdentities(t *testing.T) {
	used := &spy{}
	own := ownAccount{spy: used}
	s := NewAccountServer(own, own)
	md := bearer(userToken)

	listed, err := serve(t, md, accountv1.AccountService_ListIdentities_FullMethodName, s.ListIdentities, &accountv1.ListIdentitiesRequest{})
	expect(t, used, "ListIdentities", err)
	if i := listed.GetIdentities(); len(i) != 1 || i[0].GetIdentityId() != anIdentity.ID.String() || i[0].GetProvider() != "google" ||
		i[0].GetIssuer() != anIdentity.Issuer || i[0].GetEmail() != anIdentity.Email || i[0].GetCreateTime().GetSeconds() != 30 {
		t.Fatalf("got %v", listed)
	}
	_, err = serve(t, md, accountv1.AccountService_DeleteIdentity_FullMethodName, s.DeleteIdentity,
		&accountv1.DeleteIdentityRequest{IdentityId: "i", Password: "pw"})
	expect(t, used, "RemoveIdentity", err)
	if used.args[1] != "i" || used.args[2] != "pw" {
		t.Fatalf("got %v", used.args)
	}

	used.err = errors.New("database down")
	if _, err := serve(t, md, accountv1.AccountService_ListIdentities_FullMethodName, s.ListIdentities, &accountv1.ListIdentitiesRequest{}); err == nil {
		t.Fatal("a failure was hidden")
	}
	if _, err := serve(t, md, accountv1.AccountService_DeleteIdentity_FullMethodName, s.DeleteIdentity, &accountv1.DeleteIdentityRequest{}); err == nil {
		t.Fatal("a failure was hidden")
	}
	if _, err := s.ListIdentities(t.Context(), &accountv1.ListIdentitiesRequest{}); err == nil {
		t.Fatal("a call without a user was accepted")
	}
	if _, err := s.DeleteIdentity(t.Context(), &accountv1.DeleteIdentityRequest{}); err == nil {
		t.Fatal("a call without a user was accepted")
	}
}

func TestAppServerSetsIdentityProviders(t *testing.T) {
	used := &spy{}
	s := NewAppServer(appsSpy{spy: used}, noIcon, testDefaults)

	set, err := s.SetIdentityProvider(t.Context(), &appv1.SetIdentityProviderRequest{
		AppId:        shop.ID().String(),
		Provider:     &appv1.IdentityProvider{Id: "google", Name: "Google", Issuer: "https://accounts.google.com", ClientId: "client", TakePicture: true},
		ClientSecret: "secret",
	})
	expect(t, used, "SetIdentityProvider", err)
	if p := set.GetIdentityProviders(); len(p) != 1 || p[0].GetId() != "google" || p[0].GetClientId() != "client" || !p[0].GetTakePicture() {
		t.Fatalf("got %v", set)
	}
	if p, _ := used.args[1].(app.Provider); p.ClientSecret != "secret" || p.Name != "Google" || !p.TakePicture {
		t.Fatalf("got %+v", used.args[1])
	}
	_, err = s.RemoveIdentityProvider(t.Context(), &appv1.RemoveIdentityProviderRequest{AppId: shop.ID().String(), ProviderId: "google"})
	expect(t, used, "RemoveIdentityProvider", err)

	used.err = errors.New("database down")
	if _, err := s.RemoveIdentityProvider(t.Context(), &appv1.RemoveIdentityProviderRequest{AppId: shop.ID().String()}); err == nil {
		t.Fatal("a failure was hidden")
	}
	if _, err := s.SetIdentityProvider(t.Context(), &appv1.SetIdentityProviderRequest{AppId: shop.ID().String()}); err == nil {
		t.Fatal("an empty provider was taken")
	}
	if _, err := s.SetIdentityProvider(t.Context(), &appv1.SetIdentityProviderRequest{}); !errors.Is(err, app.ErrNotFound) {
		t.Fatalf("got %v", err)
	}
	if _, err := s.RemoveIdentityProvider(t.Context(), &appv1.RemoveIdentityProviderRequest{}); !errors.Is(err, app.ErrNotFound) {
		t.Fatalf("got %v", err)
	}
}
