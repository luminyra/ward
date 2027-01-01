package rpc

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"
	"uuid"

	"github.com/luminyra/trans"
	accountv1 "github.com/luminyra/ward/api/gen/go/ward/account/v1"
	appv1 "github.com/luminyra/ward/api/gen/go/ward/app/v1"
	"github.com/luminyra/ward/internal/domain/app"
	"github.com/luminyra/ward/internal/domain/session"
	"github.com/luminyra/ward/internal/domain/user"
	"google.golang.org/genproto/googleapis/rpc/errdetails"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/durationpb"
)

func (r appsSpy) SetUsernamePolicy(_ context.Context, id uuid.UUID, p user.UsernamePolicy) (*app.App, error) {
	a := app.Restore(shop.ID(), shop.Name(), nil, app.EmailLinks{}, shop.CreatedAt())
	if err := a.SetUsernamePolicy(p); err != nil {
		return nil, err
	}
	return a, r.record("SetUsernamePolicy", id)
}

func TestAppServerSetsAUsernamePolicy(t *testing.T) {
	used := &spy{}
	s := NewAppServer(appsSpy{spy: used}, noIcon, testDefaults)
	req := &appv1.SetUsernamePolicyRequest{
		AppId: shop.ID().String(), ChangeInterval: durationpb.New(365 * 24 * time.Hour), Hold: durationpb.New(time.Hour), Reserved: []string{"Admin"}, GivenPrefix: "shop_",
	}
	set, err := s.SetUsernamePolicy(t.Context(), req)
	expect(t, used, "SetUsernamePolicy", err)
	if p := set.GetUsernamePolicy(); p.GetChangeInterval().AsDuration() != 365*24*time.Hour || p.GetHold().AsDuration() != time.Hour ||
		!slices.Equal(p.GetReserved(), []string{"admin"}) || p.GetGivenPrefix() != "shop_" {
		t.Fatalf("got %v", p)
	}
	if _, err := s.SetUsernamePolicy(t.Context(), &appv1.SetUsernamePolicyRequest{AppId: "nope"}); !errors.Is(err, app.ErrNotFound) {
		t.Fatalf("a malformed app: %v", err)
	}
	used.err = errors.New("database down")
	if _, err := s.SetUsernamePolicy(t.Context(), req); !errors.Is(err, used.err) {
		t.Fatalf("got %v", err)
	}
}

// chose is an account whose user chose their username at a time.
type chose struct {
	ownAccount
	at     time.Time
	broken error
}

func (c chose) Profile(context.Context, session.Identity) (*user.User, error) {
	u := *ada
	u.RestoreUsernameChosenAt(&c.at)
	return &u, nil
}

func (c chose) UsernamePolicy(ctx context.Context, who session.Identity) (user.UsernamePolicy, error) {
	p, _ := c.ownAccount.UsernamePolicy(ctx, who)
	return p, c.broken
}

func TestProfileTellsTheNextUsernameChange(t *testing.T) {
	ctx, err := testAuth("").identify(t.Context(), "Bearer "+userToken, nil)
	if err != nil {
		t.Fatal(err)
	}
	account := chose{spy: &spy{}, at: time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)}
	u, err := NewAccountServer(account, nil).GetProfile(ctx, &accountv1.GetProfileRequest{})
	if err != nil || !u.GetNextUsernameChangeTime().AsTime().Equal(account.at.Add(365*24*time.Hour)) {
		t.Fatalf("got %v, %v", u, err)
	}
	// Someone who chose none is told nothing.
	if u, err = NewAccountServer(account.ownAccount, nil).GetProfile(ctx, &accountv1.GetProfileRequest{}); err != nil || u.GetNextUsernameChangeTime() != nil {
		t.Fatalf("got %v, %v", u, err)
	}
	account.broken = errors.New("database down")
	if _, err := NewAccountServer(account, nil).GetProfile(ctx, &accountv1.GetProfileRequest{}); !errors.Is(err, account.broken) {
		t.Fatalf("got %v", err)
	}
}

// Who may not sign in for a time is told until when.
func TestDisabledError(t *testing.T) {
	for until, want := range map[time.Time]string{{}: "", time.Date(2027, 1, 2, 3, 4, 5, 0, time.UTC): "2027-01-02T03:04:05Z"} {
		err := &session.DisabledError{Until: until}
		public := toPublic(err)
		if p := trans.Public(public); p.Reason != "ACCOUNT_DISABLED" || Status(err) != 403 {
			t.Errorf("got %+v, HTTP %d", p, Status(err))
		}
		var got string
		for _, d := range status.Convert(public).Details() {
			if info, ok := d.(*errdetails.ErrorInfo); ok {
				got = info.GetMetadata()["enableTime"]
			}
		}
		if got != want {
			t.Errorf("until %q, not %q", got, want)
		}
	}
}

func TestUsernamePolicyErrors(t *testing.T) {
	if got := toPublic(user.ErrUsernameReserved); !errors.Is(got, errUsernameReserved) {
		t.Errorf("reserved: %v", got)
	}
	recent := &user.UsernameChangedRecentlyError{Next: time.Date(2027, 1, 2, 3, 4, 5, 0, time.UTC)}
	public := toPublic(recent)
	st := status.Convert(public)
	if st.Code() != codes.FailedPrecondition || len(st.Details()) != 1 || Status(recent) != 400 {
		t.Fatalf("got %v, HTTP %d", st, Status(recent))
	}
	info, _ := st.Details()[0].(*errdetails.ErrorInfo)
	if info.GetReason() != "USERNAME_CHANGED_RECENTLY" || info.GetMetadata()["nextUsernameChangeTime"] != "2027-01-02T03:04:05Z" {
		t.Fatalf("got %v", info)
	}
}
