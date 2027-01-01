package rpc

import (
	"context"
	"errors"
	"fmt"
	"net/netip"
	"sync"
	"testing"
	"time"
	"uuid"

	"github.com/luminyra/resil"
	"github.com/luminyra/ward/internal/domain/app"
	"github.com/luminyra/ward/internal/domain/user"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
)

func pass(context.Context, any) (any, error) { return nil, nil }

// from returns a context of a request from the address, or from nowhere.
func from(t *testing.T, ip string) context.Context {
	if ip == "" {
		return t.Context()
	}
	return context.WithValue(t.Context(), clientIPKey{}, netip.MustParseAddr(ip))
}

func TestClientLimit(t *testing.T) {
	limit := ClientLimit(limiter{"203.0.113.7": true}, nil)
	run := func(ip string, c caller) error {
		ctx := from(t, ip)
		if c.kind != anonymous {
			ctx = context.WithValue(ctx, callerKey{}, c)
		}
		_, err := limit.Unary(ctx, nil, &grpc.UnaryServerInfo{}, pass)
		return err
	}
	if err := run("203.0.113.7", caller{}); err != nil {
		t.Fatal(err)
	}
	if err := run("198.51.100.1", caller{}); code(err) != codes.ResourceExhausted {
		t.Fatalf("got %v, want ResourceExhausted", err)
	}
	if err := run("198.51.100.1", caller{kind: operator}); err != nil {
		t.Fatal("the operator was limited")
	}
	if err := run("", caller{}); err != nil {
		t.Fatal("a call without an address was limited")
	}
	if !allow(nil, "anything") {
		t.Fatal("a missing limiter refused")
	}
}

// keyRecorder allows every key and counts the calls for each.
type keyRecorder map[string]int

func (r keyRecorder) Allow(key string) bool {
	r[key]++
	return true
}

// IPv4 addresses count one by one, IPv6 ones by their /64.
func TestClientLimitKey(t *testing.T) {
	ips := keyRecorder{}
	limit := ClientLimit(ips, nil)
	for _, ip := range []string{
		"203.0.113.7", "203.0.113.8",
		"2001:db8:1:2::1", "2001:db8:1:2:ffff:ffff:ffff:ffff", "2001:db8:1:3::1",
	} {
		if _, err := limit.Unary(from(t, ip), nil, &grpc.UnaryServerInfo{}, pass); err != nil {
			t.Fatal(err)
		}
	}
	want := keyRecorder{"203.0.113.7": 1, "203.0.113.8": 1, "2001:db8:1:2::/64": 2, "2001:db8:1:3::/64": 1}
	if len(ips) != len(want) {
		t.Fatalf("got keys %v, want %v", ips, want)
	}
	for key, n := range want {
		if ips[key] != n {
			t.Fatalf("got keys %v, want %v", ips, want)
		}
	}
}

func address(t *testing.T, s string) user.Identifier {
	t.Helper()
	email, err := user.ParseEmail(s)
	if err != nil {
		t.Fatal(err)
	}
	return email.Identifier()
}

// Spellings of one address share one key, as users compare them.
func TestAccountLimitKey(t *testing.T) {
	sources, accounts := keyRecorder{}, keyRecorder{}
	limit := AccountLimit{PerSource: counted(sources), PerAccount: counted(accounts)}
	for _, s := range []string{"ada@example.test", " Ada@Example.TEST\t", "ADA@EXAMPLE.TEST"} {
		if err := limit.Allow(from(t, "203.0.113.7"), shop, address(t, s)); err != nil {
			t.Fatal(err)
		}
	}
	key := shop.ID().String() + "/ada@example.test"
	if len(accounts) != 1 || accounts[key] != 3 || len(sources) != 1 || sources[key+"|203.0.113.7"] != 3 {
		t.Fatalf("got %v and %v", sources, accounts)
	}
	if err := (AccountLimit{}).Allow(t.Context(), shop, address(t, "ada@example.test")); err != nil {
		t.Fatalf("missing limiters refused: %v", err)
	}
}

// counter counts in this process, as the database does for every instance.
type counter struct {
	limiter Limiter
	err     error
}

func (c counter) Allow(_ context.Context, key string, _ app.Rate) (bool, error) {
	if c.err != nil {
		return false, c.err
	}
	return c.limiter.Allow(key), nil
}

func counted(l Limiter) counter { return counter{limiter: l} }

// A count that fails refuses the call with the failure.
func TestAccountLimitFails(t *testing.T) {
	broken := counter{err: errBroken}
	for name, limit := range map[string]AccountLimit{
		"per source":  {PerSource: broken},
		"per account": {PerAccount: broken},
	} {
		if err := limit.Allow(from(t, "203.0.113.7"), shop, address(t, "ada@example.test")); !errors.Is(err, errBroken) {
			t.Errorf("%s: got %v", name, err)
		}
	}
}

// accountLimit returns an AccountLimit of keyed limiters with these
// configurations.
func accountLimit(t *testing.T, perSource, perAccount resil.LimiterConfig) AccountLimit {
	t.Helper()
	source, err := resil.NewKeyedLimiter(perSource, 1000)
	if err != nil {
		t.Fatal(err)
	}
	account, err := resil.NewKeyedLimiter(perAccount, 1000)
	if err != nil {
		t.Fatal(err)
	}
	return AccountLimit{PerSource: counted(source), PerAccount: counted(account)}
}

func TestAccountLimitsPerSourceAndPerAccount(t *testing.T) {
	newLimit := func(t *testing.T) AccountLimit {
		return accountLimit(t,
			resil.LimiterConfig{Rate: 10, Per: time.Hour, Burst: 10}, resil.LimiterConfig{Rate: 50, Per: time.Hour, Burst: 50})
	}
	attempt := func(t *testing.T, limit AccountLimit, ip string) bool {
		t.Helper()
		err := limit.Allow(from(t, ip), shop, address(t, "ada@example.test"))
		if err != nil && !errors.Is(err, errRateLimited) {
			t.Fatal(err)
		}
		return err == nil
	}

	t.Run("one source is stopped and the owner is not", func(t *testing.T) {
		limit := newLimit(t)
		for i := range 30 {
			if got := attempt(t, limit, "203.0.113.1"); got != (i < 10) {
				t.Fatalf("attempt %d: allowed %v", i+1, got)
			}
		}
		if !attempt(t, limit, "198.51.100.7") {
			t.Fatal("the owner was locked out")
		}
	})

	t.Run("a /64 counts as one source", func(t *testing.T) {
		limit := newLimit(t)
		for i := range 11 {
			if got := attempt(t, limit, fmt.Sprintf("2001:db8:1:2::%x", i+1)); got != (i < 10) {
				t.Fatalf("attempt %d: allowed %v", i+1, got)
			}
		}
	})

	t.Run("many sources are stopped together", func(t *testing.T) {
		limit := newLimit(t)
		allowed := 0
		for source := range 10 {
			for range 10 {
				if attempt(t, limit, fmt.Sprintf("192.0.2.%d", source+1)) {
					allowed++
				}
			}
		}
		if allowed != 50 {
			t.Fatalf("%d attempts got through, want the account's 50", allowed)
		}
		if attempt(t, limit, "198.51.100.7") {
			t.Fatal("a fresh source got past the account's budget")
		}
	})

	t.Run("calls without a client address count per account", func(t *testing.T) {
		limit := newLimit(t)
		for i := range 51 {
			if got := attempt(t, limit, ""); got != (i < 50) {
				t.Fatalf("attempt %d: allowed %v", i+1, got)
			}
		}
	})
}

// Concurrent calls from many sources share the buckets safely.
func TestAccountLimitsConcurrently(t *testing.T) {
	limit := accountLimit(t,
		resil.LimiterConfig{Rate: 5, Per: time.Hour, Burst: 3}, resil.LimiterConfig{Rate: 10, Per: time.Hour, Burst: 6})
	email := address(t, "ada@example.test")
	var mu sync.Mutex
	allowed := 0
	var wg sync.WaitGroup
	for source := range 8 {
		ctx := from(t, fmt.Sprintf("192.0.2.%d", source+1))
		for range 4 {
			wg.Go(func() {
				if limit.Allow(ctx, shop, email) == nil {
					mu.Lock()
					allowed++
					mu.Unlock()
				}
			})
		}
	}
	wg.Wait()
	if allowed != 6 {
		t.Fatalf("%d calls were allowed, want the account's burst of 6", allowed)
	}
}

// Entries of codes count against the address across accounts too, and what
// one source is refused costs the account nothing.
func TestAccountLimitPerAddress(t *testing.T) {
	sources, addresses, accounts := keyRecorder{}, keyRecorder{}, keyRecorder{}
	limit := AccountLimit{PerSource: counted(sources), PerAddress: counted(addresses), PerAccount: counted(accounts)}
	for _, email := range []string{"ada@example.test", "bob@example.test"} {
		if err := limit.Allow(from(t, "203.0.113.7"), shop, address(t, email)); err != nil {
			t.Fatal(err)
		}
	}
	if len(addresses) != 1 || addresses["203.0.113.7"] != 2 || len(sources) != 2 || len(accounts) != 2 {
		t.Fatalf("got %v, %v and %v", sources, addresses, accounts)
	}
	limit.PerAddress = counted(limiter{})
	if err := limit.Allow(from(t, "203.0.113.7"), shop, address(t, "eve@example.test")); !errors.Is(err, errRateLimited) || len(accounts) != 2 {
		t.Fatalf("got %v with %v", err, accounts)
	}
}

// Texts count against the address and the user who cause them, then the app.
func TestTextLimit(t *testing.T) {
	sources, apps := keyRecorder{}, keyRecorder{}
	limit := TextLimit{PerSource: counted(sources), PerApp: counted(apps)}
	user := uuid.NewV7()
	if err := limit.Allow(from(t, "203.0.113.7"), shop, user); err != nil {
		t.Fatal(err)
	}
	if err := limit.Allow(t.Context(), shop, uuid.UUID{}); err != nil {
		t.Fatal(err)
	}
	if len(sources) != 2 || sources["203.0.113.7"] != 1 || sources["user/"+user.String()] != 1 || apps[shop.ID().String()] != 2 {
		t.Fatalf("got %v and %v", sources, apps)
	}
	for name, spent := range map[string]counter{"address": counted(limiter{}), "user": counted(limiter{"203.0.113.7": true})} {
		limit.PerSource = spent
		if err := limit.Allow(from(t, "203.0.113.7"), shop, user); !errors.Is(err, errRateLimited) || apps[shop.ID().String()] != 2 {
			t.Fatalf("%s over its limit: %v, %v", name, err, apps)
		}
	}
}
