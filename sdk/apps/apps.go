// Package apps is for a service whose operators choose, while it runs, which
// apps of ward it serves, such as in its web console. A [Directory] asks ward
// what the apps are called and whether a secret key is one of an app's, and a
// [Verifier] checks the access tokens of apps that come and go.
package apps

import (
	"cmp"
	"context"
	"errors"
	"net/http"
	"slices"
	"sync"
	"time"

	ward "github.com/luminyra/ward/sdk"
	"github.com/luminyra/ward/sdk/leavers"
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
	now := d.now()
	d.mu.Lock()
	var ask []string
	for _, id := range ids {
		if x, ok := d.known[id]; !ok || now.Sub(x.at) > profileTTL {
			ask = append(ask, id)
		}
	}
	asks := len(ask) > 0 && !now.Before(d.down)
	if asks {
		// Whoever comes meanwhile takes what is known, and does not wait too.
		d.down = now.Add(cmp.Or(d.Timeout, 5*time.Second))
	}
	d.mu.Unlock()
	if asks {
		found, err := d.ask(ctx, ask)
		d.mu.Lock()
		switch {
		case err == nil:
			d.down = time.Time{}
			if d.known == nil || len(d.known)+len(ask) > maxKnown {
				d.known = map[string]profile{}
			}
			for _, id := range ask {
				d.known[id] = profile{found[id], now}
			}
		case ctx.Err() != nil:
			d.down = time.Time{} // it was the caller who gave up.
		default:
			d.down = now.Add(profileRetry)
		}
		d.mu.Unlock()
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

// Has reports whether ward has an app now.
func (d *Directory) Has(ctx context.Context, id string) (bool, error) {
	found, err := d.ask(ctx, []string{id})
	_, ok := found[id]
	return ok, err
}

// CheckKey reports whether key is one of the app's secret keys, an rk_ key that
// only reads among them. With the key of another app, a service would take all
// its users for deleted.
func (d *Directory) CheckKey(ctx context.Context, id, key string) (bool, error) {
	ctx, cancel := context.WithTimeout(ctx, 2*cmp.Or(d.Timeout, 5*time.Second))
	defer cancel()
	err := leavers.Checker{Ward: d.URL, App: id, Key: key, Client: d.Client}.Confirm(ctx)
	if errors.Is(err, leavers.ErrKey) {
		return false, nil
	}
	return err == nil, err
}

func (d *Directory) ask(ctx context.Context, ids []string) (map[string]ward.AppProfile, error) {
	ctx, cancel := context.WithTimeout(ctx, cmp.Or(d.Timeout, 5*time.Second))
	defer cancel()
	return ward.AppProfiles(ctx, d.Client, d.URL, ids...)
}

// Verifier checks the access tokens, and the identities that a gateway signed,
// of the apps that a service serves at the moment. Set the fields before the
// first call. It is safe for concurrent use.
//
// A token of an app that is served no longer may pass for a while: ask whether
// the service serves the app of the ward.Identity, which it has to look up
// anyway.
type Verifier struct {
	// Apps returns the IDs of the apps that are served. It is called for each
	// token.
	Apps func() []string
	// Config is all but the Apps.
	Config ward.VerifierConfig

	mu   sync.Mutex
	apps []string
	now  *ward.Verifier
}

// ErrNoApps says that the service serves no app, so that no token is for it.
var ErrNoApps = errors.New("ward: no app is served")

// Authenticate is ward.Verifier.Authenticate, or fails with [ErrNoApps].
func (v *Verifier) Authenticate(ctx context.Context, authorization string) (context.Context, error) {
	now, err := v.Current()
	if err != nil {
		return ctx, err
	}
	return now.Authenticate(ctx, authorization)
}

// Current returns a verifier of the apps that are served now, or fails with
// [ErrNoApps]. It is the same one until an app is added.
func (v *Verifier) Current() (*ward.Verifier, error) {
	apps := v.Apps()
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.now == nil || slices.ContainsFunc(apps, func(app string) bool { return !slices.Contains(v.apps, app) }) {
		if len(apps) == 0 {
			return nil, ErrNoApps
		}
		cfg := v.Config
		cfg.Apps = apps
		now, err := ward.NewVerifier(cfg)
		if err != nil {
			return nil, err
		}
		v.now, v.apps = now, slices.Clone(apps)
	}
	return v.now, nil
}
