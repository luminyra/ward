package ward

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"
	"uuid"

	appbus "github.com/luminyra/ward/internal/application/app"
	appcmd "github.com/luminyra/ward/internal/application/app/command"
	"github.com/luminyra/ward/internal/domain/app"
)

// forgotten records what the cache is told to drop.
type forgotten struct{ got []string }

func (f *forgotten) ForgetApp(id uuid.UUID) { f.got = append(f.got, "app "+id.String()) }
func (f *forgotten) ForgetOrigins()         { f.got = append(f.got, "origins") }
func (f *forgotten) ForgetSecretKey(digest app.Digest) {
	f.got = append(f.got, "key "+string(digest[:1]))
}

type result[C, R any] struct {
	r   R
	err error
}

func (s result[C, R]) Handle(context.Context, C) (R, error) { return s.r, s.err }

func TestForgetChanges(t *testing.T) {
	a := app.Restore(uuid.NewV7(), "Shop", nil, app.EmailLinks{}, time.Now())
	digest := app.Digest{'k'}
	key := app.RestoreSecretKey(uuid.NewV7(), a.ID(), digest, "sk_…", time.Now(), nil)
	failed := errors.New("database down")
	f := &forgotten{}
	bus := forgetChanges(appbus.CommandBus{
		CreateApp:         result[appcmd.CreateAppCommand, *app.App]{r: a},
		SetAllowedOrigins: result[appcmd.SetAllowedOriginsCommand, *app.App]{err: failed},
		SetEmailLinks:     result[appcmd.SetEmailLinksCommand, *app.App]{r: a},
		CreateSecretKey:   result[appcmd.CreateSecretKeyCommand, appcmd.CreatedSecretKey]{},
		RevokeSecretKey:   result[appcmd.RevokeSecretKeyCommand, *app.SecretKey]{r: key},
	}, f)
	ctx := t.Context()
	_, _ = bus.CreateApp.Handle(ctx, appcmd.CreateAppCommand{})
	// A failed change may have been partly applied: forget anyway.
	if _, err := bus.SetAllowedOrigins.Handle(ctx, appcmd.SetAllowedOriginsCommand{AppID: a.ID()}); !errors.Is(err, failed) {
		t.Fatalf("the error was lost: %v", err)
	}
	_, _ = bus.SetEmailLinks.Handle(ctx, appcmd.SetEmailLinksCommand{AppID: a.ID()})
	_, _ = bus.CreateSecretKey.Handle(ctx, appcmd.CreateSecretKeyCommand{})
	_, _ = bus.RevokeSecretKey.Handle(ctx, appcmd.RevokeSecretKeyCommand{})
	want := []string{"app " + a.ID().String(), "app " + a.ID().String(), "origins", "app " + a.ID().String(), "key " + string(digest[:1])}
	if !slices.Equal(f.got, want) {
		t.Fatalf("forgot %q, want %q", f.got, want)
	}
}
