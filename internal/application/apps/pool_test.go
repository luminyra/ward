package apps_test

import (
	"context"
	"errors"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"
	"uuid"

	"github.com/luminyra/veto"
	"github.com/luminyra/ward/internal/application/apps"
	"github.com/luminyra/ward/internal/domain/app"
	"github.com/luminyra/ward/internal/domain/challenge"
	"github.com/luminyra/ward/internal/domain/session"
	"github.com/luminyra/ward/internal/domain/user"
	"github.com/luminyra/ward/pkg/clock"
)

func TestSharingUsersAndSignUp(t *testing.T) {
	ctx := t.Context()
	s := &store{apps: map[uuid.UUID]*app.App{}}
	manager := &apps.Manager{Apps: s, Cache: &cache{}, Clock: clock.Fixed(now)}
	shop, err := manager.Create(ctx, apps.NewApp{Name: "Shop"})
	if err != nil || shop.PoolID() != shop.ID() || !slices.Equal(shop.SignUp(), []user.Kind{user.EmailKind}) {
		t.Fatalf("create: %v", err)
	}
	blog, err := manager.Create(ctx, apps.NewApp{Name: "Blog", ShareUsersWith: shop.ID().String(), CloseSignUp: true})
	if err != nil || blog.PoolID() != shop.PoolID() || len(blog.SignUp()) != 0 || !shop.SignsUp(user.EmailKind) {
		t.Fatalf("create sharing: %v", err)
	}
	for _, unknown := range []string{"nope", uuid.NewV7().String()} {
		_, err := manager.Create(ctx, apps.NewApp{Name: "Lost", ShareUsersWith: unknown})
		if invalid, ok := errors.AsType[*veto.Error](err); !ok || invalid.Violations[0].Field != "share_users_with" {
			t.Fatalf("share with %q: %v", unknown, err)
		}
	}
	if len(s.apps) != 2 {
		t.Fatalf("%d apps were created", len(s.apps))
	}

	got, err := manager.SetSignUp(ctx, blog.ID(), []user.Kind{user.UsernameKind}, "")
	if err != nil || got.SignsUp(user.EmailKind) || !got.SignsUp(user.UsernameKind) {
		t.Fatalf("set sign up: %v", err)
	}
	if got, err = manager.SetSignUp(ctx, blog.ID(), nil, ""); err != nil || got.SignsUp(user.EmailKind) || got.SignsUp(user.UsernameKind) {
		t.Fatalf("close sign up: %v", err)
	}
	if _, err := manager.SetSignUp(ctx, uuid.NewV7(), []user.Kind{user.EmailKind}, ""); !errors.Is(err, app.ErrNotFound) {
		t.Fatalf("unknown app: %v", err)
	}
}

// poolReads lists the store's apps, the oldest first, as the database does.
type poolReads struct{ appReads }

func (r poolReads) AllApps(context.Context) ([]*app.App, error) {
	return slices.SortedFunc(maps.Values(r.apps), func(a, b *app.App) int { return strings.Compare(a.ID().String(), b.ID().String()) }), nil
}

// inviteKeys holds the apps that have an invitation key.
type inviteKeys map[uuid.UUID]bool

func (k inviteKeys) Configured(id uuid.UUID) bool { return k[id] }

func TestInviteOnlyNeedsTheKeysOfThePool(t *testing.T) {
	ctx := t.Context()
	s, c, keys := newStore(), &cache{}, inviteKeys{}
	m := &apps.Manager{Apps: s, Reads: poolReads{appReads{store: s}}, Cache: c, Clock: clock.Fixed(now), Invites: keys}
	create := func(n apps.NewApp) *app.App {
		t.Helper()
		a, err := m.Create(ctx, n)
		if err != nil {
			t.Fatal(err)
		}
		return a
	}
	shop := create(apps.NewApp{Name: "Shop"})
	blog := create(apps.NewApp{Name: "Blog", ShareUsersWith: shop.ID().String()})
	quiet := create(apps.NewApp{Name: "Quiet", ShareUsersWith: shop.ID().String(), CloseSignUp: true})
	other := create(apps.NewApp{Name: "Other"})
	c.forgot()
	set := func(a *app.App, policy string) error {
		_, err := m.SetSignUp(ctx, a.ID(), a.SignUp(), policy)
		return err
	}
	refused := func(err error, by *app.App) {
		t.Helper()
		invalid, ok := errors.AsType[*veto.Error](err)
		if !ok || invalid.Violations[0].Field != "admission" || invalid.Violations[0].Reason != "NO_INVITATION_KEY" || !strings.Contains(err.Error(), by.ID().String()) {
			t.Fatalf("got %v, want a refusal for %s", err, by.Name())
		}
	}
	refused(set(shop, app.InviteOnly), shop)
	keys[shop.ID()] = true
	refused(set(shop, app.InviteOnly), blog) // it signs up too, and could not check a code
	keys[blog.ID()] = true
	if shop.Admission() != app.Open || len(c.forgot()) != 0 {
		t.Fatal("a refused policy changed something")
	}
	// The app that signs nobody up needs no key, and one of another pool has no say.
	if err := set(shop, app.InviteOnly); err != nil || shop.Admission() != app.InviteOnly {
		t.Fatal(err)
	}
	got := c.forgot()
	for _, a := range []*app.App{shop, blog, quiet} {
		if !slices.Contains(got, "app "+a.ID().String()) {
			t.Errorf("%s is still cached with the old policy", a.Name())
		}
	}
	if slices.Contains(got, "app "+other.ID().String()) {
		t.Error("an app of another pool was forgotten")
	}
	// An app that is invite_only already keeps working without a key: Deck sends
	// the policy back with every change of the identifiers.
	clear(keys)
	if err := set(shop, app.InviteOnly); err != nil {
		t.Fatal(err)
	}
	if err := set(shop, app.Closed); err != nil {
		t.Fatal(err)
	}
}

func TestAPoolSharesItsUsernamePolicy(t *testing.T) {
	ctx := t.Context()
	s, c := newStore(), &cache{}
	m := &apps.Manager{Apps: s, Reads: poolReads{appReads{store: s}}, Cache: c, Clock: clock.Fixed(now)}
	shop, err := m.Create(ctx, apps.NewApp{Name: "Shop"})
	if err != nil {
		t.Fatal(err)
	}
	blog, err := m.Create(ctx, apps.NewApp{Name: "Blog", ShareUsersWith: shop.ID().String()})
	if err != nil {
		t.Fatal(err)
	}
	c.forgot()
	got, err := m.SetUsernamePolicy(ctx, shop.ID(), user.UsernamePolicy{Reserved: []string{"Admin"}})
	if err != nil || !slices.Equal(got.UsernamePolicy().Reserved, []string{"admin"}) {
		t.Fatalf("set: %v", err)
	}
	if forgot := c.forgot(); !slices.Contains(forgot, "app "+shop.ID().String()) || !slices.Contains(forgot, "app "+blog.ID().String()) {
		t.Fatalf("forgot %v", forgot)
	}
	if _, err := m.SetUsernamePolicy(ctx, uuid.NewV7(), user.UsernamePolicy{}); !errors.Is(err, app.ErrNotFound) {
		t.Fatalf("unknown app: %v", err)
	}
}

func TestAPoolSharesItsPasswordPolicy(t *testing.T) {
	ctx := t.Context()
	s, c := newStore(), &cache{}
	m := &apps.Manager{Apps: s, Reads: poolReads{appReads{store: s}}, Cache: c, Clock: clock.Fixed(now)}
	shop, err := m.Create(ctx, apps.NewApp{Name: "Shop"})
	if err != nil {
		t.Fatal(err)
	}
	blog, err := m.Create(ctx, apps.NewApp{Name: "Blog", ShareUsersWith: shop.ID().String()})
	if err != nil {
		t.Fatal(err)
	}
	c.forgot()
	got, err := m.SetPasswordPolicy(ctx, shop.ID(), apps.PasswordRules{MinLength: 14})
	if err != nil || got.PasswordPolicy().MinLength != 14 {
		t.Fatalf("set: %v", err)
	}
	if forgot := c.forgot(); !slices.Contains(forgot, "app "+shop.ID().String()) || !slices.Contains(forgot, "app "+blog.ID().String()) {
		t.Fatalf("forgot %v", forgot)
	}
	if _, err := m.SetPasswordPolicy(ctx, uuid.NewV7(), apps.PasswordRules{}); !errors.Is(err, app.ErrNotFound) {
		t.Fatalf("unknown app: %v", err)
	}
}

// What needs the deployment's configuration is checked against it, and limits
// on accounts are those of the pool.
func TestPoliciesMeetTheDeployment(t *testing.T) {
	ctx := t.Context()
	s, c := newStore(), &cache{}
	m := &apps.Manager{Apps: s, Reads: poolReads{appReads{store: s}}, Cache: c, Clock: clock.Fixed(now), Defaults: app.Defaults{AccessTTL: 2 * time.Hour}}
	shop, err := m.Create(ctx, apps.NewApp{Name: "Shop"})
	if err != nil {
		t.Fatal(err)
	}
	blog, err := m.Create(ctx, apps.NewApp{Name: "Blog", ShareUsersWith: shop.ID().String()})
	if err != nil {
		t.Fatal(err)
	}
	on, off := true, false
	if _, err := m.SetPasswordPolicy(ctx, shop.ID(), apps.PasswordRules{BreachCheck: &on}); err == nil {
		t.Fatal("a check without an API was turned on")
	}
	if got, err := m.SetPasswordPolicy(ctx, shop.ID(), apps.PasswordRules{BreachCheck: &off}); err != nil || !got.PasswordPolicy().AllowBreached {
		t.Fatalf("turning the check off: %v", err)
	}
	m.Defaults.Breaches = true
	if got, err := m.SetPasswordPolicy(ctx, shop.ID(), apps.PasswordRules{BreachCheck: &on}); err != nil || got.PasswordPolicy().AllowBreached {
		t.Fatalf("turning the check on: %v", err)
	}
	if _, err := m.SetSessionTimes(ctx, shop.ID(), session.Times{Idle: 2 * time.Hour, Lifetime: 24 * time.Hour}); err == nil {
		t.Fatal("sessions may idle for no longer than an access token lasts")
	}
	if got, err := m.SetSessionTimes(ctx, shop.ID(), session.Times{Idle: 3 * time.Hour, Lifetime: 24 * time.Hour}); err != nil || got.SessionTimes().Idle != 3*time.Hour {
		t.Fatalf("set: %v", err)
	}
	if got, err := m.SetSessionTimes(ctx, shop.ID(), session.Times{}); err != nil || got.SessionTimes().Set() {
		t.Fatalf("back to the deployment's: %v", err)
	}
	c.forgot()
	hour := func(n int) app.Rate { return app.Rate{Max: n, Window: time.Hour} }
	rates := app.AccountRates{Login: app.RatePair{PerSource: hour(5), PerAccount: hour(20)}}
	if got, err := m.SetAccountRates(ctx, shop.ID(), rates); err != nil || got.AccountRates() != rates {
		t.Fatalf("set: %v", err)
	}
	if forgot := c.forgot(); !slices.Contains(forgot, "app "+blog.ID().String()) {
		t.Fatalf("forgot %v", forgot)
	}
	if _, err := m.SetCodePolicy(ctx, uuid.NewV7(), challenge.Policy{}); !errors.Is(err, app.ErrNotFound) {
		t.Fatalf("unknown app: %v", err)
	}
	if got, err := m.SetDeviceLoginLifetime(ctx, shop.ID(), 5*time.Minute); err != nil || got.DeviceLoginLifetime() != 5*time.Minute {
		t.Fatalf("set: %v", err)
	}
	if got, err := m.SetTextRate(ctx, shop.ID(), hour(100)); err != nil || got.TextRate() != hour(100) {
		t.Fatalf("set: %v", err)
	}
}
