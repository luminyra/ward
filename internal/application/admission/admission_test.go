package admission_test

import (
	"context"
	"errors"
	"testing"
	"time"
	"uuid"

	"github.com/luminyra/ward/internal/application/admission"
	"github.com/luminyra/ward/internal/domain/app"
	"github.com/luminyra/ward/internal/domain/user"
)

type attempt struct {
	trace                   string
	confirm, commit, lookup error
}

func (a *attempt) Tx(ctx context.Context, write func(context.Context) error) error {
	if err := write(ctx); err != nil {
		return err
	}
	return a.commit
}
func (a *attempt) Get(context.Context, uuid.UUID) (*user.User, error) { return nil, a.lookup }
func (a *attempt) Reserve(context.Context, string, string, string) (string, error) {
	a.trace += "reserve "
	return "reservation", nil
}
func (a *attempt) Confirm(context.Context, string, string, string) error {
	a.trace += "confirm "
	return a.confirm
}
func (a *attempt) Release(context.Context, string, string, string) error {
	a.trace += "release "
	return nil
}

func TestAdmissionTransaction(t *testing.T) {
	fail := errors.New("failed")
	for name, tc := range map[string]struct {
		write, confirm, commit, lookup error
		want                           string
	}{
		"success":           {want: "reserve write confirm "},
		"duplicate":         {write: fail, want: "reserve write release "},
		"confirmation lost": {confirm: fail, want: "reserve write confirm release "},
		"rolled back":       {commit: fail, lookup: user.ErrNotFound, want: "reserve write confirm release "},
		"committed":         {commit: fail, want: "reserve write confirm "},
		"uncertain":         {commit: fail, lookup: fail, want: "reserve write confirm "},
	} {
		t.Run(name, func(t *testing.T) {
			a := app.Restore(uuid.NewV7(), "Shop", nil, app.EmailLinks{}, time.Now())
			if err := a.SetAdmission(app.InviteOnly); err != nil {
				t.Fatal(err)
			}
			f := &attempt{confirm: tc.confirm, commit: tc.commit, lookup: tc.lookup}
			err := admission.Create(t.Context(), f, f, f, a, "invite", uuid.NewV7(), func(context.Context) error { f.trace += "write "; return tc.write })
			if f.trace != tc.want || (err == nil) != (name == "success") {
				t.Fatalf("%q, %v", f.trace, err)
			}
		})
	}
}
