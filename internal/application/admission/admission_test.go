package admission_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"
	"uuid"

	"github.com/luminyra/ward/internal/application/admission"
	"github.com/luminyra/ward/internal/domain/app"
)

// attempt is a sign-up's database and invitation service, which fail as told
// and trace what is asked of them.
type attempt struct {
	trace                            []string
	reservation                      string
	reserve, redeem, commit, commit2 error
	retry                            bool
	inTx                             bool
}

func (a *attempt) note(what string) {
	if a.inTx {
		what = "tx:" + what
	}
	a.trace = append(a.trace, what)
}

func (a *attempt) Tx(ctx context.Context, write func(context.Context) error) error {
	run := func(commit error) error {
		a.inTx = true
		defer func() { a.inTx = false }()
		if err := write(ctx); err != nil {
			return err
		}
		return commit
	}
	err := run(a.commit)
	if a.retry {
		err = run(a.commit2)
	}
	return err
}

func (a *attempt) Reserve(_ context.Context, _, code, holder, _ string) (string, error) {
	a.note("reserve " + code + " for " + holder)
	return a.reservation, a.reserve
}

func (a *attempt) Redeem(context.Context, string, string, string) error {
	a.note("redeem")
	return a.redeem
}

func (a *attempt) Release(ctx context.Context, _, reservation, _ string) error {
	if ctx.Err() != nil {
		a.note("canceled")
	}
	a.note("release " + reservation)
	return errors.New("lost too")
}

func TestCreateByInvitation(t *testing.T) {
	fail := errors.New("failed")
	for name, tc := range map[string]struct {
		attempt attempt
		writes  []error // of each try; the last repeats
		want    string
	}{
		"success":           {want: "tx:write, tx:redeem"},
		"refused":           {attempt: attempt{reserve: admission.ErrInvalid}, want: ""},
		"reserve lost":      {attempt: attempt{reserve: admission.ErrUnavailable}, want: "release "},
		"duplicate":         {writes: []error{fail}, want: "tx:write, release r1"},
		"not staged":        {attempt: attempt{redeem: fail}, want: "tx:write, tx:redeem, release r1"},
		"uncertain commit":  {attempt: attempt{commit: fail}, want: "tx:write, tx:redeem"},
		"retried":           {attempt: attempt{commit: fail, retry: true}, want: "tx:write, tx:redeem, tx:write, tx:redeem"},
		"duplicate, second": {attempt: attempt{commit: fail, retry: true}, writes: []error{nil, fail}, want: "tx:write, tx:redeem, tx:write, release r1"},
	} {
		t.Run(name, func(t *testing.T) {
			a := app.Restore(uuid.NewV7(), "Shop", nil, app.EmailLinks{}, time.Now())
			if err := a.SetAdmission(app.InviteOnly); err != nil {
				t.Fatal(err)
			}
			f := &tc.attempt
			f.reservation = "r1"
			// The caller hangs up: what is reserved must be released all the same.
			ctx, cancel := context.WithCancel(t.Context())
			cancel()
			tries := 0
			err := admission.Create(ctx, f, f, admission.SignUp{App: a, Code: " invite ", UserID: uuid.NewV7(), Holder: "ada"}, func(context.Context) error {
				f.note("write")
				tries++
				if len(tc.writes) == 0 {
					return nil
				}
				return tc.writes[min(tries, len(tc.writes))-1]
			})
			want := []string{"reserve invite for ada"}
			if tc.want != "" {
				want = append(want, strings.Split(tc.want, ", ")...)
			}
			if !slices.Equal(f.trace, want) {
				t.Errorf("did %q, want %q", f.trace, want)
			}
			if ok := name == "success" || name == "retried"; (err == nil) != ok {
				t.Errorf("got %v", err)
			}
		})
	}
}
