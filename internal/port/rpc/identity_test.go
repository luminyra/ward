package rpc

import (
	"context"
	"errors"
	"slices"
	"testing"
	"uuid"

	appv1 "github.com/luminyra/ward/api/gen/go/ward/app/v1"
	"github.com/luminyra/ward/internal/domain/app"
	"github.com/luminyra/ward/internal/domain/user"
)

func (r appsSpy) SetSignUp(_ context.Context, id uuid.UUID, kinds []user.Kind, admission string) (*app.App, error) {
	a := app.Restore(shop.ID(), shop.Name(), nil, app.EmailLinks{}, shop.CreatedAt())
	if err := a.SetSignUp(kinds); err != nil {
		return nil, err
	}
	return a, r.record("SetSignUp", id, kinds)
}

func TestAppServerSetsSignUp(t *testing.T) {
	used := &spy{}
	s := NewAppServer(appsSpy{spy: used}, noIcon, testDefaults)
	set, err := s.SetSignUp(t.Context(), &appv1.SetSignUpRequest{AppId: shop.ID().String(), Identifiers: []string{"username", "email"}})
	expect(t, used, "SetSignUp", err)
	if !slices.Equal(set.GetSignUp(), []string{"username", "email"}) || set.GetPoolId() != shop.ID().String() {
		t.Fatalf("got %v", set)
	}
	if _, err := s.SetSignUp(t.Context(), &appv1.SetSignUpRequest{AppId: "nope"}); !errors.Is(err, app.ErrNotFound) {
		t.Fatalf("a malformed app: %v", err)
	}
	used.err = errors.New("database down")
	if _, err := s.SetSignUp(t.Context(), &appv1.SetSignUpRequest{AppId: shop.ID().String(), Identifiers: []string{"email"}}); !errors.Is(err, used.err) {
		t.Fatalf("got %v", err)
	}
}

func TestTakenIdentifiersAreReported(t *testing.T) {
	for err, want := range map[error]error{user.ErrUsernameTaken: errUsernameTaken, user.ErrPhoneTaken: errPhoneTaken} {
		if got := toPublic(err); !errors.Is(got, want) {
			t.Errorf("%v is reported as %v", err, got)
		}
	}
}
