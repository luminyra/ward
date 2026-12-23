package ward

import (
	"context"
	"errors"
	"testing"
	"time"
	"uuid"

	"github.com/luminyra/resil"
	"github.com/luminyra/seal"
	"github.com/luminyra/seal/workload"
	"github.com/luminyra/ward/authz"
	"github.com/luminyra/ward/internal/adapter/jwt"
	"github.com/luminyra/ward/internal/application/machines"
	"github.com/luminyra/ward/internal/domain/machine"
	"github.com/luminyra/ward/pkg/clock"
)

// What a platform service asks about a caller does not count against the
// caller's own budget, nor against another service's.
func TestServiceLookupBudget(t *testing.T) {
	const issuer = "https://auth.test"
	key, err := seal.GenerateKey("ES256")
	if err != nil {
		t.Fatal(err)
	}
	ring, err := seal.NewKeyRing(key)
	if err != nil {
		t.Fatal(err)
	}
	keys := jwt.Keys{Access: ring}
	issue, err := jwt.NewMachines(issuer, issuer+"/oauth2/token", keys, time.Minute, clock.System{})
	if err != nil {
		t.Fatal(err)
	}
	token := func() string {
		s, _, err := issue.IssueMachine(t.Context(), machines.MachineToken{AppID: uuid.NewV7(), MachineID: machine.FormatID(uuid.NewV7()), Kind: "agent", KeyID: "k"})
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	limiter := func(burst int) *resil.KeyedLimiter {
		l, err := resil.NewKeyedLimiter(resil.LimiterConfig{Rate: 1, Per: time.Hour, Burst: burst}, 100)
		if err != nil {
			t.Fatal(err)
		}
		return l
	}
	authenticate := authenticateAuthz(nil, nil, jwt.NewVerifier(issuer, keys, clock.System{}), limiter(1), limiter(3))
	spend := func(ctx context.Context, token string, budget int) {
		t.Helper()
		for i := range budget + 1 {
			a, err := authenticate(ctx, token)
			if limited := errors.Is(err, authz.ErrRateLimited); limited != (i == budget) || !limited && (err != nil || a.Kind != authz.KindMachine || a.Key != "k") {
				t.Fatalf("call %d of %d: %+v %v", i+1, budget, a, err)
			}
		}
	}
	first := token()
	coffer := workload.WithCaller(t.Context(), workload.Caller{Service: "coffer"})
	atoll := workload.WithCaller(t.Context(), workload.Caller{Service: "atoll"})
	spend(t.Context(), first, 1)
	spend(coffer, first, 3)
	spend(atoll, first, 3)
	spend(coffer, token(), 3)
	if _, err := authenticate(coffer, first+"x"); !errors.Is(err, authz.ErrDenied) {
		t.Fatal(err)
	}
}
