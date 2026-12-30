package apps_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"testing"

	ward "github.com/luminyra/ward/sdk/go"
	"github.com/luminyra/ward/sdk/go/apps"
)

// checks is at how many in a row an app must be missing.
const checks = 24

func appN(n int) string { return fmt.Sprintf("0198c0de-0000-7000-8000-%012d", n) }

// sweeper is a service with apps, at a ward that has there.
type sweeper struct {
	*apps.Sweep
	t             *testing.T
	there         []string
	answer        func() (*http.Response, error) // in place of ward's, when set.
	apps, removed []string
	fails         error
	logs          strings.Builder
}

func newSweeper(t *testing.T, there ...string) *sweeper {
	s := &sweeper{t: t, there: there, apps: slices.Clone(there)}
	s.Sweep = &apps.Sweep{
		Directory: &apps.Directory{URL: "https://ward.test", Client: &http.Client{Transport: s}},
		Apps:      func(context.Context) ([]string, error) { return s.apps, nil },
		Remove: func(_ context.Context, app string) error {
			if s.fails != nil {
				return s.fails
			}
			s.removed = append(s.removed, app)
			s.apps = slices.DeleteFunc(slices.Clone(s.apps), func(id string) bool { return id == app })
			return nil
		},
		Logger: slog.New(slog.NewTextHandler(&s.logs, nil)),
	}
	return s
}

// RoundTrip answers as ward does.
func (s *sweeper) RoundTrip(r *http.Request) (*http.Response, error) {
	if s.answer != nil {
		return s.answer()
	}
	all := []ward.AppProfile{}
	for _, id := range r.URL.Query()["app_id"] {
		if slices.Contains(s.there, id) {
			all = append(all, ward.AppProfile{AppID: id, Name: "x"})
		}
	}
	body, err := json.Marshal(map[string]any{"apps": all})
	return answer(http.StatusOK, string(body)), err
}

func answer(code int, body string) *http.Response {
	return &http.Response{StatusCode: code, Body: io.NopCloser(strings.NewReader(body))}
}

func (s *sweeper) gone(app string) {
	s.there = slices.DeleteFunc(slices.Clone(s.there), func(id string) bool { return id == app })
}

// run checks n times and wants every error to match want, and removed to be
// what was removed since the start.
func (s *sweeper) run(what string, n int, want error, removed ...string) {
	s.t.Helper()
	for i := range n {
		if err := s.Run(s.t.Context()); !errors.Is(err, want) || (err == nil) != (want == nil) {
			s.t.Fatalf("%s: check %d: %v", what, i+1, err)
		}
	}
	if !slices.Equal(s.removed, removed) {
		s.t.Fatalf("%s: removed %v, want %v", what, s.removed, removed)
	}
}

func TestSweep(t *testing.T) {
	s := newSweeper(t, appN(1), appN(2), appN(3))
	s.run("all there", 2*checks, nil)
	s.gone(appN(2))
	s.run("missing", checks-1, nil)
	if n := strings.Count(s.logs.String(), "level=WARN"); n != 1 || !strings.Contains(s.logs.String(), "app="+appN(2)) {
		t.Errorf("told %d times: %s", n, s.logs.String())
	}
	s.there = append(s.there, appN(2))
	s.run("back", 1, nil)
	s.gone(appN(2))
	s.run("counted anew", checks-1, nil)
	s.fails = errors.New("boom")
	s.run("not removed", 2, s.fails)
	s.fails = nil
	s.run("removed", 1, nil, appN(2))
	s.run("once", checks, nil, appN(2))
}

// While ward does not say which apps it has, none is missing, and it does not
// count for the next check either.
func TestSweepWithoutAnAnswer(t *testing.T) {
	status := func(code int, body string) func() (*http.Response, error) {
		return func() (*http.Response, error) { return answer(code, body), nil }
	}
	for name, instead := range map[string]func() (*http.Response, error){
		"refused":       status(http.StatusUnauthorized, `{"apps":[]}`),
		"forbidden":     status(http.StatusForbidden, `{"apps":[]}`),
		"not found":     status(http.StatusNotFound, `{"apps":[]}`),
		"too often":     status(http.StatusTooManyRequests, `{"apps":[]}`),
		"down":          status(http.StatusBadGateway, ""),
		"another page":  status(http.StatusOK, "<html>"),
		"other JSON":    status(http.StatusOK, `{}`),
		"no connection": func() (*http.Response, error) { return nil, io.ErrUnexpectedEOF },
	} {
		t.Run(name, func(t *testing.T) {
			s := newSweeper(t, appN(1), appN(2), appN(3))
			s.gone(appN(3))
			s.run("missing", checks-1, nil)
			s.answer = instead
			for range 2 * checks {
				if err := s.Run(t.Context()); err == nil {
					t.Fatal("no error")
				}
			}
			s.run("nothing", 0, nil)
			s.answer = nil
			s.run("ward is back", 1, nil, appN(3))
		})
	}
	s := newSweeper(t, appN(1))
	s.Directory = &apps.Directory{}
	if err := s.Run(t.Context()); err == nil {
		t.Error("without an address")
	}
}

func TestSweepStopsWhenMostAreGone(t *testing.T) {
	s := newSweeper(t, appN(1), appN(2), appN(3))
	s.there = nil
	s.run("all of three", 2*checks, apps.ErrMostGone)
	if log := s.logs.String(); !strings.Contains(log, "level=ERROR") || !strings.Contains(log, "nothing was removed") {
		t.Errorf("logged %q", log)
	}
	s.there = []string{appN(1)}
	s.run("two of three", 2*checks, apps.ErrMostGone)

	alone := newSweeper(t, appN(1))
	alone.there = nil
	alone.run("the only one", 2*checks, apps.ErrMostGone)
	// The operators' app shows that it is the right ward.
	alone.Witness, alone.there = appN(9), []string{appN(9)}
	alone.run("the only one, by a ward that has the witness", checks, nil, appN(1))

	s = newSweeper(t, appN(1), appN(2), appN(3), appN(4))
	s.Witness = appN(9)
	s.gone(appN(4))
	s.run("the witness is gone", 2*checks, apps.ErrMostGone)
	s.apps = append(s.apps, appN(9)) // which the service has, too.
	s.run("the witness of its own", 2*checks, apps.ErrMostGone)
}

// An ID that ward cannot have made is not one that ward deleted.
func TestSweepForeignIDs(t *testing.T) {
	s := newSweeper(t, appN(1), appN(2))
	s.apps = append(s.apps, "shop", "", strings.ToUpper("0198c0de-0000-7000-8000-00000000000a"))
	s.run("foreign", 2*checks, nil)
}

// A removal that was cut short is ended, without a wait and once.
func TestSweepBegun(t *testing.T) {
	s := newSweeper(t, appN(1))
	s.Begun = func(context.Context) ([]string, error) { return []string{"old", appN(1)}, nil }
	s.fails = errors.New("boom")
	s.run("cut short", 1, s.fails)
	s.fails = nil
	s.run("ended", 3, nil, "old")
}
