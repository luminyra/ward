package ward

import (
	"cmp"
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/luminyra/seal"
	"github.com/luminyra/ward/event"
)

// ErrEnded says that a token is right, and of a session that ward ended, of a
// user or machine that it disabled or deleted, or of an app that it deleted,
// since it gave the token. It matches seal.ErrUnauthenticated.
var ErrEnded = fmt.Errorf("%w: the session has ended", seal.ErrUnauthenticated)

// DefaultEndedTTL is how long an Ended remembers without a TTL: ward's default
// tokens.access_ttl, and a minute for clocks that differ.
const DefaultEndedTTL = 16 * time.Minute

// Ended remembers the sessions that ward ended, the users and machines that it
// disabled or deleted, and the apps that it deleted, for as long as an access token from before may
// still be used: a token is checked without asking ward, and says nothing of
// what happened since.
//
// Every process has to hear every event, so give each a consumer of its own
// instead of one that replicas share, which starts TTL back: what was ended
// before the process started counts too. The zero value is ready to use, and
// a nil one remembers nothing. It is safe for concurrent use.
type Ended struct {
	// TTL is how long to remember, from the time of the event: ward's
	// tokens.access_ttl and some more for clocks that differ. Zero is
	// DefaultEndedTTL. Do not change it after the first call.
	TTL time.Duration
	// Now is the clock. Nil means time.Now.
	Now func() time.Time

	mu    sync.RWMutex
	known map[endedKey]endedAt
	swept time.Time
}

// endedKey is a session of an app, a user or machine of one, or, with neither,
// the app itself.
type endedKey struct{ app, session, user string }

// endedAt is the last that ward said of a key, as events may arrive in another
// order than they happened.
type endedAt struct {
	at    time.Time
	ended bool
}

func (e *Ended) now() time.Time {
	if e.Now != nil {
		return e.Now()
	}
	return time.Now()
}

func (e *Ended) ttl() time.Duration { return cmp.Or(e.TTL, DefaultEndedTTL) }

// Since returns the time from which a consumer has to deliver ward's events.
func (e *Ended) Since() time.Time { return e.now().Add(-e.ttl()) }

// Check returns ErrEnded for a caller whose session has ended, or who was
// disabled or deleted, or whose app was deleted, and nil for others.
func (e *Ended) Check(id Identity) error {
	if e == nil {
		return nil
	}
	since := e.Since()
	e.mu.RLock()
	defer e.mu.RUnlock()
	// Without a session or a user, a key is that of the app.
	for _, k := range []endedKey{{app: id.AppID}, {app: id.AppID, session: id.SessionID}, {app: id.AppID, user: id.UserID}} {
		if x := e.known[k]; x.ended && x.at.After(since) {
			return ErrEnded
		}
	}
	return nil
}

// Events are the functions that note what ward ends. They never fail.
func (e *Ended) Events() Events {
	return Events{
		SessionEnded: func(_ context.Context, m event.Message[event.SessionData]) error {
			if m.Data.SessionID != "" {
				e.note(endedKey{app: m.Data.AppID, session: m.Data.SessionID}, m.Timestamp, true)
			}
			return nil
		},
		User: func(_ context.Context, m event.Message[event.UserData]) error {
			if u := m.Data.User; u.UserID != "" {
				e.note(endedKey{app: m.Data.AppID, user: u.UserID}, m.Timestamp, m.Type == event.UserDeleted || u.Disabled)
			}
			return nil
		},
		Machine: func(_ context.Context, m event.Message[event.MachineData]) error {
			if x := m.Data.Machine; x.MachineID != "" {
				e.note(endedKey{app: m.Data.AppID, user: x.MachineID}, m.Timestamp, m.Type == event.MachineDeleted || x.Disabled)
			}
			return nil
		},
		App: func(_ context.Context, m event.Message[event.AppData]) error {
			if m.Data.AppID != "" {
				e.note(endedKey{app: m.Data.AppID}, m.Timestamp, true)
			}
			return nil
		},
	}
}

func (e *Ended) note(k endedKey, at time.Time, ended bool) {
	now := e.now()
	if at.IsZero() || at.After(now) {
		at = now
	}
	since := now.Add(-e.ttl())
	if !at.After(since) {
		return
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.known == nil {
		e.known = map[endedKey]endedAt{}
	}
	if x, ok := e.known[k]; !ok || !x.at.After(at) {
		e.known[k] = endedAt{at, ended}
	}
	if now.Sub(e.swept) < time.Minute {
		return
	}
	e.swept = now
	for k, x := range e.known {
		if !x.at.After(since) {
			delete(e.known, k)
		}
	}
}
