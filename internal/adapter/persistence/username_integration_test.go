//go:build integration

package persistence_test

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"sync"
	"testing"
	"time"
	"uuid"

	"github.com/luminyra/cask"
	"github.com/luminyra/cask/casktest"
	"github.com/luminyra/ward/internal/adapter/persistence"
	"github.com/luminyra/ward/internal/adapter/persistence/migrations"
	"github.com/luminyra/ward/internal/domain/app"
	"github.com/luminyra/ward/internal/domain/user"
)

// names is a pool whose users have usernames.
type names struct {
	t    *testing.T
	db   *cask.DB
	app  *app.App
	repo *persistence.UserRepository
}

func newNames(t *testing.T, hold time.Duration) names {
	t.Helper()
	db := casktest.Open(t, "WARD_TEST_DATABASE_URL", migrations.FS)
	n := names{t: t, db: db, app: newApp(t, db), repo: persistence.NewUserRepository(db)}
	n.hold(hold)
	return n
}

func (n names) hold(d time.Duration) {
	n.t.Helper()
	if err := persistence.NewAppRepository(n.db).Update(n.t.Context(), n.app.ID(), func(a *app.App) error {
		return a.SetUsernamePolicy(user.UsernamePolicy{Hold: d})
	}); err != nil {
		n.t.Fatal(err)
	}
}

func (n names) add(username string) (uuid.UUID, error) {
	id, err := user.ParseUsername(username)
	if err != nil {
		n.t.Fatal(err)
	}
	u, err := user.Register(uuid.NewV7(), n.app.PoolID(), id, "", "hash", time.Now())
	if err != nil {
		n.t.Fatal(err)
	}
	return u.ID(), n.repo.Add(n.t.Context(), u)
}

func (n names) rename(ctx context.Context, id uuid.UUID, username string) error {
	name, err := user.ParseUsername(username)
	if err != nil {
		return err
	}
	return n.repo.Update(ctx, id, func(u *user.User) error { return u.SetUsername(name, user.UsernamePolicy{}, time.Now()) })
}

func (n names) held() string {
	n.t.Helper()
	var got string
	if err := n.db.Pool().QueryRowContext(n.t.Context(), `SELECT coalesce(string_agg(key, ' ' ORDER BY key), '') FROM username_holds`).Scan(&got); err != nil {
		n.t.Fatal(err)
	}
	return got
}

func TestUsernamesAreHeldForWhoLeftThem(t *testing.T) {
	n := newNames(t, time.Hour)
	ctx := t.Context()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	taken := func(err error) {
		t.Helper()
		if !errors.Is(err, user.ErrUsernameTaken) {
			t.Fatalf("got %v, want ErrUsernameTaken", err)
		}
	}
	ada, err := n.add("Ada")
	must(err)
	grace, err := n.add("grace")
	must(err)
	if u, err := n.repo.Get(ctx, ada); err != nil || u.UsernameChosenAt() == nil {
		t.Fatalf("the choice at sign-up was not kept: %v", err)
	}

	must(n.rename(ctx, ada, "ADA")) // another case leaves nothing
	must(n.rename(ctx, ada, "countess"))
	taken(n.rename(ctx, grace, "ada"))
	_, err = n.add("aDa")
	taken(err)
	if n.held() != "ada" {
		t.Fatalf("held %q", n.held())
	}
	// Who left it may have it again, which leaves the other one.
	must(n.rename(ctx, ada, "ada"))
	taken(n.rename(ctx, grace, "countess"))
	if n.held() != "countess" {
		t.Fatalf("held %q", n.held())
	}
	// The name of a deleted account is held too.
	must(n.repo.Delete(ctx, ada))
	taken(n.rename(ctx, grace, "ada"))
	if err := n.repo.Delete(ctx, ada); !errors.Is(err, user.ErrNotFound) {
		t.Fatalf("deleted twice: %v", err)
	}
	// Housekeeping leaves them until their time is over.
	if _, err := n.repo.DeleteExpiredHolds(ctx); err != nil || n.held() != "ada countess" {
		t.Fatalf("held %q, %v", n.held(), err)
	}
	if _, err := n.db.Pool().ExecContext(ctx, `UPDATE username_holds SET left_at = left_at - interval '1 hour'`); err != nil {
		t.Fatal(err)
	}
	must(n.rename(ctx, grace, "ada"))
	if gone, err := n.repo.DeleteExpiredHolds(ctx); err != nil || gone != 1 || n.held() != "grace" {
		t.Fatalf("%d expired, held %q, %v", gone, n.held(), err)
	}
	// Without a hold names are free, those held before too.
	n.hold(0)
	_, err = n.add("grace")
	must(err)
	must(n.rename(ctx, grace, "hopper"))
	_, err = n.add("ada")
	must(err)
	if n.held() != "" {
		t.Fatalf("held %q", n.held())
	}
}

// Whoever claims a username while its owner leaves it waits for them, and then
// finds it held. Of several who claim a free one, one gets it.
func TestUsernamesAtTheSameTime(t *testing.T) {
	n := newNames(t, time.Hour)
	ctx := t.Context()
	ada, err := n.add("ada")
	if err != nil {
		t.Fatal(err)
	}
	grace, err := n.add("grace")
	if err != nil {
		t.Fatal(err)
	}
	claimed := make(chan error, 1)
	if err := n.db.Tx(ctx, func(tx context.Context) error {
		if err := n.rename(tx, ada, "countess"); err != nil {
			return err
		}
		go func() { claimed <- n.rename(ctx, grace, "ada") }()
		// The claim waits at the unique index for this transaction.
		deadline := time.Now().Add(10 * time.Second)
		for waiting := 0; waiting == 0; time.Sleep(10 * time.Millisecond) {
			if err := n.db.Pool().QueryRowContext(ctx, `SELECT count(*) FROM pg_stat_activity
				WHERE datname = current_database() AND wait_event_type = 'Lock' AND query LIKE '%identifiers%'`).Scan(&waiting); err != nil {
				return err
			}
			if time.Now().After(deadline) {
				return errors.New("the claim does not wait")
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := <-claimed; !errors.Is(err, user.ErrUsernameTaken) {
		t.Fatalf("claimed a name as it was left: %v", err)
	}

	var claims []uuid.UUID
	for i := range 8 {
		id, err := n.add("user" + strconv.Itoa(i))
		if err != nil {
			t.Fatal(err)
		}
		claims = append(claims, id)
	}
	results := make([]error, len(claims))
	var group sync.WaitGroup
	for i, id := range claims {
		group.Go(func() { results[i] = n.rename(ctx, id, "hopper") })
	}
	group.Wait()
	got := 0
	for _, err := range results {
		if err == nil {
			got++
		} else if !errors.Is(err, user.ErrUsernameTaken) {
			t.Errorf("a claim failed with %v", err)
		}
	}
	if got != 1 {
		t.Fatalf("%d users got the name", got)
	}
}

func TestAPoolHasOneUsernameAndPasswordPolicy(t *testing.T) {
	db := casktest.Open(t, "WARD_TEST_DATABASE_URL", migrations.FS)
	ctx := t.Context()
	repo := persistence.NewAppRepository(db)
	want := user.UsernamePolicy{ChangeInterval: 365 * 24 * time.Hour, Hold: 90 * 24 * time.Hour, Reserved: []string{"admin", "official"}, GivenPrefix: "shop_"}
	shop, alone := newApp(t, db), newApp(t, db)
	join := func() *app.App {
		t.Helper()
		a, err := app.New(uuid.NewV7(), "Blog", time.Now())
		if err != nil {
			t.Fatal(err)
		}
		a.JoinPool(shop.PoolID())
		if err := repo.Add(ctx, a); err != nil {
			t.Fatal(err)
		}
		return a
	}
	before := join()
	if err := repo.Update(ctx, shop.ID(), func(a *app.App) error { return a.SetUsernamePolicy(want) }); err != nil {
		t.Fatal(err)
	}
	if err := repo.Update(ctx, shop.ID(), func(a *app.App) error {
		return a.SetPasswordPolicy(user.PasswordPolicy{MinLength: 14, AllowBreached: true})
	}); err != nil {
		t.Fatal(err)
	}
	rates := app.AccountRates{Login: app.RatePair{PerSource: app.Rate{Max: 5, Window: time.Hour}, PerAccount: app.Rate{Max: 20, Window: 2 * time.Hour}}}
	if err := repo.Update(ctx, shop.ID(), func(a *app.App) error { return a.SetAccountRates(rates) }); err != nil {
		t.Fatal(err)
	}
	after := join()
	if err := repo.Update(ctx, after.ID(), func(a *app.App) error { return a.Rename("Journal") }); err != nil {
		t.Fatal(err)
	}
	for _, of := range []struct {
		app  *app.App
		want user.UsernamePolicy
	}{{shop, want}, {before, want}, {after, want}, {alone, user.UsernamePolicy{}}} {
		a, err := repo.Get(ctx, of.app.ID())
		if err != nil {
			t.Fatal(err)
		}
		if got := a.UsernamePolicy(); got.ChangeInterval != of.want.ChangeInterval || got.Hold != of.want.Hold || !slices.Equal(got.Reserved, of.want.Reserved) || got.GivenPrefix != of.want.GivenPrefix {
			t.Errorf("%s has %+v, want %+v", a.Name(), got, of.want)
		}
		length := 14
		if of.app == alone {
			length = user.DefaultPasswordLength
		}
		if shares := of.app != alone; (a.AccountRates() == rates) != shares || a.PasswordPolicy().AllowBreached != shares {
			t.Errorf("%s has the rates %+v and the password policy %+v", a.Name(), a.AccountRates(), a.PasswordPolicy())
		}
		if got := a.PasswordPolicy().MinLength; got != length {
			t.Errorf("%s asks for passwords of %d characters, want %d", a.Name(), got, length)
		}
	}
}

// Users without a username are to be named only where the pool gives them.
func TestToBeNamed(t *testing.T) {
	n := newNames(t, 0)
	ctx := t.Context()
	if _, err := n.add("ada"); err != nil {
		t.Fatal(err)
	}
	address, err := user.ParseEmail("grace@example.test")
	if err != nil {
		t.Fatal(err)
	}
	grace, err := user.Register(uuid.NewV7(), n.app.PoolID(), address.Identifier(), "", "hash", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if err := n.repo.Add(ctx, grace); err != nil {
		t.Fatal(err)
	}
	if got, err := n.repo.ToBeNamed(ctx, 10); err != nil || len(got) != 0 {
		t.Fatalf("in a pool that gives none: %v, %v", got, err)
	}
	policy := user.UsernamePolicy{GivenPrefix: "shop_"}
	if err := persistence.NewAppRepository(n.db).Update(ctx, n.app.ID(), func(a *app.App) error { return a.SetUsernamePolicy(policy) }); err != nil {
		t.Fatal(err)
	}
	if got, err := n.repo.ToBeNamed(ctx, 10); err != nil || !slices.Equal(got, []persistence.Unnamed{{UserID: grace.ID(), AppID: n.app.ID()}}) {
		t.Fatalf("got %v, %v", got, err)
	}
	if err := n.repo.Update(ctx, grace.ID(), func(u *user.User) error { return user.GiveUsername(ctx, n.repo, u, policy) }); err != nil {
		t.Fatal(err)
	}
	if got, err := n.repo.ToBeNamed(ctx, 10); err != nil || len(got) != 0 {
		t.Fatalf("once named: %v, %v", got, err)
	}
}
