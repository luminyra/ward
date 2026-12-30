// Package apps is for a service whose operators choose, while it runs, which
// apps of ward it serves, such as in its web console. A [Directory] asks ward
// what the apps are called and whether a secret key is one of an app's, and a
// [Verifier] checks the access tokens of apps that come and go.
package apps

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"sync"
	"time"

	"github.com/luminyra/seal/pass"
	"github.com/luminyra/ward/event"
	ward "github.com/luminyra/ward/sdk/go"
	"github.com/luminyra/ward/sdk/go/leavers"
	"google.golang.org/grpc"
)

const (
	// profileTTL is how long a profile is kept, and profileRetry how long ward
	// is not asked again after it did not answer: a console asks at each page.
	profileTTL   = time.Minute
	profileRetry = 10 * time.Second
	// maxKnown is how many profiles are kept.
	maxKnown = 10_000
)

// Directory asks ward over HTTP about its apps. Set the fields before the first
// call and do not change them after. The methods are safe for concurrent use.
type Directory struct {
	// URL is where ward serves HTTP, such as https://auth.example.com.
	URL string
	// Client is for a ward behind mutual TLS or service discovery. Nil is
	// http.DefaultClient.
	Client *http.Client
	// Timeout bounds one question. Zero is 5 seconds.
	Timeout time.Duration
	// Now is the clock. Nil means time.Now.
	Now func() time.Time

	mu    sync.Mutex
	known map[string]profile
	down  time.Time // when ward may be asked again.
	// asking is closed once the question that is under way is answered, and nil
	// while there is none.
	asking chan struct{}
}

type profile struct {
	ward.AppProfile // without an ID when ward does not have the app.

	at time.Time
}

func (d *Directory) now() time.Time {
	if d.Now != nil {
		return d.Now()
	}
	return time.Now()
}

// Profiles returns the names and icons of the apps, by ID, for people to read.
// They may be a minute old. It fails for none: an app that ward does not have,
// or does not tell of while it does not answer, is there with its ID for a name.
func (d *Directory) Profiles(ctx context.Context, ids ...string) map[string]ward.AppProfile {
	for d.refresh(ctx, ids) {
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	out := make(map[string]ward.AppProfile, len(ids))
	for _, id := range ids {
		p := d.known[id].AppProfile
		p.AppID, p.Name = id, cmp.Or(p.Name, id)
		out[id] = p
	}
	return out
}

// refresh asks ward about those of ids that are not known, or not lately. It
// reports whether to call it again: when somebody else was asking, whom it
// waited for because some of ids were not known at all.
func (d *Directory) refresh(ctx context.Context, ids []string) (again bool) {
	now, unknown := d.now(), false
	d.mu.Lock()
	var ask []string
	for _, id := range ids {
		x, ok := d.known[id]
		if !ok || now.Sub(x.at) > profileTTL {
			ask = append(ask, id)
		}
		unknown = unknown || !ok
	}
	if len(ask) == 0 || now.Before(d.down) {
		d.mu.Unlock()
		return false
	}
	if others := d.asking; others != nil {
		d.mu.Unlock()
		if !unknown {
			return false // what is known is good enough.
		}
		select {
		case <-others:
			return true
		case <-ctx.Done():
			return false
		}
	}
	done := make(chan struct{})
	d.asking = done
	d.mu.Unlock()

	found, err := d.ask(ctx, ask)
	d.mu.Lock()
	defer d.mu.Unlock()
	d.asking = nil
	close(done)
	switch {
	case err == nil:
		if d.known == nil || len(d.known)+len(ask) > maxKnown {
			d.known = map[string]profile{}
		}
		for _, id := range ask {
			d.known[id] = profile{found[id], now}
		}
	case ctx.Err() == nil: // else it was the caller who gave up.
		d.down = now.Add(profileRetry)
	}
	return false
}

// Has reports whether ward has an app now.
func (d *Directory) Has(ctx context.Context, id string) (bool, error) {
	found, err := d.ask(ctx, []string{id})
	_, ok := found[id]
	return ok, err
}

// deletedWithin is how long after an app.deleted event ward may still tell of
// the app: another instance of ward, or a proxy before it, has it for a minute.
const deletedWithin = 10 * time.Minute

// WhenDeleted returns the function for ward.Events.App of a service that deletes
// what it keeps of an app that ward deleted. It calls remove once ward itself
// says that it does not have the app: an event deletes everything of an app, and
// whoever can publish one could otherwise make a service do so.
//
// It fails, so that the event comes again, when remove fails, when ward does not
// answer, and for ten minutes after the event while ward still has the app. After
// that the event is wrong, as when ward was restored from a backup: it is logged
// at error and dropped, as is any event of a nil Directory, or one without a URL,
// which cannot ask. A nil logger is slog.Default.
func (d *Directory) WhenDeleted(remove func(ctx context.Context, app string) error, logger *slog.Logger) func(context.Context, event.Message[event.AppData]) error {
	logger = cmp.Or(logger, slog.Default())
	return func(ctx context.Context, m event.Message[event.AppData]) error {
		app := m.Data.AppID
		if app == "" {
			return nil
		}
		if d == nil || d.URL == "" {
			logger.ErrorContext(ctx, "what is kept of a deleted app stays: without ward's address nobody can confirm that it was deleted", slog.String("app", app))
			return nil
		}
		has, err := d.Has(ctx, app)
		switch {
		case err != nil:
			return fmt.Errorf("asking ward whether it deleted the app %s: %w", app, err)
		case !has:
			return remove(ctx, app)
		case d.now().Sub(m.Timestamp) < deletedWithin:
			return fmt.Errorf("ward still has the app %s, whose deletion it told of", app)
		}
		logger.ErrorContext(ctx, "an event says that ward deleted an app, which ward still has; nothing was deleted", slog.String("app", app), slog.String("event", m.ID))
		return nil
	}
}

// CheckKey reports whether key is one of the app's secret keys, an rk_ key that
// only reads among them. With the key of another app, a service would take all
// its users for deleted.
func (d *Directory) CheckKey(ctx context.Context, id, key string) (bool, error) {
	ok, _, err := d.KeyAccess(ctx, id, key)
	return ok, err
}

// KeyAccess checks whether key belongs to the app and, if so, whether it
// can only read. An inconclusive answer returns an error and two false values.
func (d *Directory) KeyAccess(ctx context.Context, id, key string) (ok, readOnly bool, err error) {
	ctx, cancel := context.WithTimeout(ctx, d.keyTimeout())
	defer cancel()
	readOnly, err = d.checker(id, key).ConfirmAccess(ctx)
	if errors.Is(err, leavers.ErrKey) {
		return false, false, nil
	}
	return err == nil, readOnly, err
}

// CheckReader reports whether key is one of the app's secret keys that only
// read, rk_, by ward's own word. It is for a service that only looks users up:
// with a full key it could give a user of the app any role. It fails when ward
// does not answer, which says nothing of the key.
func (d *Directory) CheckReader(ctx context.Context, id, key string) (bool, error) {
	ctx, cancel := context.WithTimeout(ctx, d.keyTimeout())
	defer cancel()
	err := d.checker(id, key).ConfirmReader(ctx)
	if errors.Is(err, leavers.ErrKey) {
		return false, nil
	}
	return err == nil, err
}

func (d *Directory) keyTimeout() time.Duration {
	return 2 * cmp.Or(d.Timeout, 5*time.Second)
}

func (d *Directory) checker(id, key string) leavers.Checker {
	return leavers.Checker{Ward: d.URL, App: id, Key: key, Client: d.Client}
}

func (d *Directory) ask(ctx context.Context, ids []string) (map[string]ward.AppProfile, error) {
	ctx, cancel := context.WithTimeout(ctx, cmp.Or(d.Timeout, 5*time.Second))
	defer cancel()
	return ward.AppProfiles(ctx, d.Client, d.URL, ids...)
}

// Verifier checks the access tokens, and the identities that a gateway signed,
// of the apps that a service serves at the moment, and refuses those of any
// other. Set the fields before the first call. It is safe for concurrent use.
//
// Ward's keys are fetched and cached once for all apps: one that is added or
// turned on needs no answer of ward's.
type Verifier struct {
	// Apps returns the IDs of the apps that are served. It is called for each
	// token.
	Apps func() []string
	// Config is all but the Apps.
	Config ward.VerifierConfig
	// Logger has a line at info for each call that is refused with ErrNotServed,
	// with the app: whoever made it has a right token, and may ask why it fails.
	// Nil means slog.Default.
	Logger *slog.Logger
	// Ended, when set, has callers refused whose session has ended, or who were
	// disabled or deleted, although their token is still good.
	Ended *ward.Ended

	mu    sync.Mutex
	known []string // every app that was served since the start.
	now   *ward.Verifier
}

var (
	// ErrNotServed says that a token, or an identity that a gateway signed, is
	// right, and of an app that the service serves no longer. One of an app that
	// it has not served since it started is seal.ErrUnauthenticated instead.
	// Its Forbidden method has trans answer 403.
	ErrNotServed error = notServed{}
	// ErrNoApps says that the service serves no app at all, and matches
	// ErrNotServed. Tokens are still checked first, unless there was none since
	// the service started.
	ErrNoApps = fmt.Errorf("%w: there is none", ErrNotServed)
)

type notServed struct{}

func (notServed) Error() string { return "ward: the app is not served" }

// Forbidden reports that the caller is known, and may not come in.
func (notServed) Forbidden() bool { return true }

// Authenticate is ward.Verifier.Authenticate for the apps that are served, or
// fails with [ErrNotServed].
func (v *Verifier) Authenticate(ctx context.Context, authorization string) (context.Context, error) {
	return v.authenticate(ctx, func(now *ward.Verifier) (context.Context, error) { return now.Authenticate(ctx, authorization) })
}

// AuthenticateRequest is ward.Verifier.AuthenticateRequest for the apps that
// are served, or fails with [ErrNotServed].
func (v *Verifier) AuthenticateRequest(r *http.Request) (context.Context, error) {
	return v.authenticate(r.Context(), func(now *ward.Verifier) (context.Context, error) { return now.AuthenticateRequest(r) })
}

// authenticate returns what check does, for a user of an app that is served,
// and else ctx.
func (v *Verifier) authenticate(ctx context.Context, check func(*ward.Verifier) (context.Context, error)) (context.Context, error) {
	now, err := v.current()
	if err != nil {
		return ctx, err
	}
	verified, err := check(now)
	if err != nil {
		return ctx, err
	}
	id, _ := ward.FromContext(verified)
	if err := v.served(ctx, id); err != nil {
		return ctx, err
	}
	return verified, nil
}

// ReadIdentity is ward.Verifier.ReadIdentity for the apps that are served, or
// fails with [ErrNotServed].
func (v *Verifier) ReadIdentity(c pass.Carrier) (ward.Identity, error) {
	now, err := v.current()
	if err != nil {
		return ward.Identity{}, err
	}
	id, err := now.ReadIdentity(c)
	if err == nil {
		err = v.served(context.Background(), id)
	}
	if err != nil {
		return ward.Identity{}, err
	}
	return id, nil
}

func (v *Verifier) served(ctx context.Context, id ward.Identity) error {
	apps := v.Apps()
	if slices.Contains(apps, id.AppID) {
		return v.Ended.Check(id)
	}
	attrs := []slog.Attr{slog.String("app", id.AppID)}
	if method, ok := grpc.Method(ctx); ok {
		attrs = append(attrs, slog.String("rpc.method", method))
	}
	cmp.Or(v.Logger, slog.Default()).LogAttrs(ctx, slog.LevelInfo, "refused a user of an app that is not served", attrs...)
	if len(apps) == 0 {
		return ErrNoApps
	}
	return ErrNotServed
}

// current returns a verifier that takes the apps that are served now, and those
// that were, which served refuses by name.
func (v *Verifier) current() (*ward.Verifier, error) {
	apps := v.Apps()
	v.mu.Lock()
	defer v.mu.Unlock()
	if len(apps) == 0 && v.now == nil {
		return nil, ErrNoApps
	}
	known := slices.Clone(v.known)
	for _, app := range apps {
		if !slices.Contains(known, app) {
			known = append(known, app)
		}
	}
	if v.now != nil && len(known) == len(v.known) {
		return v.now, nil
	}
	var now *ward.Verifier
	var err error
	if v.now == nil {
		cfg := v.Config
		cfg.Apps = known
		now, err = ward.NewVerifier(cfg)
	} else {
		now, err = v.now.ForApps(known...)
	}
	if err != nil {
		return nil, err
	}
	v.now, v.known = now, known
	return now, nil
}
