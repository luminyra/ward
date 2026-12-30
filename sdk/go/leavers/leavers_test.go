package leavers

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

const (
	app = "11111111-1111-4111-8111-111111111111"
	key = "sk_right"
)

// id makes the UUID that ends in n.
func id(n int) string { return fmt.Sprintf("aaaaaaaa-aaaa-4aaa-8aaa-%012d", n) }

const (
	noUser    = `{"title":"Not Found","status":404,"details":[{"@type":"type.googleapis.com/google.rpc.ErrorInfo","reason":"USER_NOT_FOUND","domain":"ward.luminyra.dev"}]}`
	noMachine = `{"details":[{"reason":"MACHINE_NOT_FOUND","domain":"ward.luminyra.dev"}]}`
)

// fakeWard answers as ward does: 200 about who is there, and what answers says
// about the rest, or else that they were deleted.
type fakeWard struct {
	*httptest.Server
	mu      sync.Mutex
	there   map[string]bool
	answers map[string]func(http.ResponseWriter)
	asked   map[string]int
}

func newWard(t *testing.T, there ...string) *fakeWard {
	f := &fakeWard{there: map[string]bool{}, answers: map[string]func(http.ResponseWriter){}, asked: map[string]int{}}
	for _, id := range there {
		f.there[id] = true
	}
	f.Server = httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(f.Close)
	return f
}

func (f *fakeWard) count(id string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.asked[id]
}

func (f *fakeWard) set(id string, answer func(http.ResponseWriter)) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.answers[id] = answer
}

func answer404(body string) func(http.ResponseWriter) { return with(http.StatusNotFound, body) }

func with(code int, body string) func(http.ResponseWriter) {
	return func(w http.ResponseWriter) { w.WriteHeader(code); _, _ = fmt.Fprint(w, body) }
}

func (f *fakeWard) serve(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if r.URL.Path == "/oauth2/revoke" {
		f.asked["revoke"]++
		if custom := f.answers["revoke"]; custom != nil {
			custom(w)
		} else if r.Method != http.MethodPost || r.PostFormValue("client_id") != app || r.PostFormValue("client_secret") != key || r.PostFormValue("token") == "" {
			with(http.StatusUnauthorized, `{"error":"invalid_client"}`)(w)
		}
		return
	}
	id := r.URL.Path[strings.LastIndex(r.URL.Path, "/")+1:]
	f.asked[id]++
	machine := strings.HasPrefix(id, "machine_")
	switch custom := f.answers[id]; {
	case r.Method != http.MethodGet || r.Header.Get("Authorization") != "Bearer "+key || machine != strings.HasPrefix(r.URL.Path, "/v1/machines/"):
		w.WriteHeader(http.StatusBadRequest)
	case custom != nil:
		custom(w)
	case f.there[id]:
		_, _ = fmt.Fprint(w, `{}`)
	case machine:
		answer404(noMachine)(w)
	default:
		answer404(noUser)(w)
	}
}

// service is one that keeps a word about each user.
type service struct {
	has       map[string]string
	handled   []string
	described int
	finished  int
	fail      map[string]error
}

func (s *service) sweep(f *fakeWard, out *strings.Builder, yes bool, ids ...string) Sweep {
	return Sweep{
		Ward: f.URL + "/", App: app, Key: key, IDs: ids, Yes: yes, Out: out,
		Known: func(context.Context) ([]string, error) { return slices.Sorted(maps.Keys(s.has)), nil },
		Describe: func(_ context.Context, id string) (string, error) {
			s.described++
			if what, ok := s.has[id]; ok {
				return what, nil
			}
			return "", ErrUnknown
		},
		Delete: func(_ context.Context, id string) (string, error) {
			if err := s.fail[id]; err != nil {
				return "", err
			}
			what := s.has[id]
			delete(s.has, id)
			s.handled = append(s.handled, id)
			return what, nil
		},
		Finish: func(context.Context) error { s.finished++; return nil },
	}
}

func check(t *testing.T, got error, want error, out *strings.Builder, lines ...string) {
	t.Helper()
	if !errors.Is(got, want) || want == nil && got != nil {
		t.Errorf("error %v, want %v", got, want)
	}
	if want := strings.Join(lines, "\n") + "\n"; len(lines) > 0 && out.String() != want {
		t.Errorf("output:\n%s\nwant:\n%s", out, want)
	}
	if strings.Contains(out.String()+fmt.Sprint(got), key) {
		t.Error("the key is in the output")
	}
}

func TestSweepAll(t *testing.T) {
	f := newWard(t, id(1))
	s := &service{has: map[string]string{id(1): "a", id(2): "3 orders", "machine_" + id(3): "a grant", "somebody": "x", strings.ToUpper(id(4)): "x"}}
	var out strings.Builder
	err := s.sweep(f, &out, false).Run(t.Context())
	check(t, err, nil, &out,
		id(2)+"  deleted at ward, would delete 3 orders",
		"machine_"+id(3)+"  deleted at ward, would delete a grant",
		"Total: 2 to delete, 1 still at ward, 2 not IDs of ward's. Nothing was changed: run it again with -yes to delete.")
	if len(s.handled) != 0 || s.finished != 0 || f.count("somebody") != 0 {
		t.Errorf("changed %v, finished %d", s.handled, s.finished)
	}

	out.Reset()
	err = s.sweep(f, &out, true).Run(t.Context())
	check(t, err, nil, &out,
		id(2)+"  deleted at ward, deleted 3 orders",
		"machine_"+id(3)+"  deleted at ward, deleted a grant",
		"Total: 2 deleted, 1 still at ward, 2 not IDs of ward's.")
	if s.finished != 1 || f.count(id(2)) != 3 {
		t.Errorf("finished %d times, asked %d", s.finished, f.count(id(2)))
	}

	out.Reset()
	err = s.sweep(f, &out, true).Run(t.Context())
	check(t, err, nil, &out, "Total: 0 deleted, 1 still at ward, 2 not IDs of ward's.")
}

func TestSweepNamed(t *testing.T) {
	f := newWard(t, id(1), id(9))
	s := &service{has: map[string]string{id(1): "a", id(2): "b", id(3): "c", id(9): "d"}}
	var out strings.Builder
	err := s.sweep(f, &out, true, id(2), id(1), id(7), "so\nme", id(2)).Run(t.Context())
	check(t, err, nil, &out,
		`"so\nme"  is not an ID of ward's, skipped`,
		id(1)+"  is still at ward, left alone",
		id(2)+"  deleted at ward, deleted b",
		id(7)+"  no record of it, or handled before; skipped",
		"Total: 1 deleted, 1 still at ward, 1 without a record, 1 not IDs of ward's.")
	if f.count(id(3)) != 0 {
		t.Error("asked about who was not named")
	}

	// None of the named is there: another one of the app's proves the ward.
	out.Reset()
	check(t, s.sweep(f, &out, true, id(3)).Run(t.Context()), nil, &out,
		id(3)+"  deleted at ward, deleted c", "Total: 1 deleted, 0 still at ward.")

	// Nobody does.
	s.has = map[string]string{id(4): "a", id(5): "b", "x": "c"}
	for _, ids := range [][]string{{id(4)}, nil} {
		out.Reset()
		check(t, s.sweep(f, &out, true, ids...).Run(t.Context()), ErrNobody, &out)
		if !strings.HasSuffix(out.String(), "Nothing was deleted.\n") || strings.Contains(out.String(), "deleted at ward") {
			t.Errorf("output: %s", &out)
		}
	}
	if len(s.has) != 3 || f.count(id(5)) == 0 {
		t.Errorf("deleted, or did not look on: %v", s.has)
	}

	// A service without anybody has nothing to stop for.
	s.has = nil
	out.Reset()
	check(t, s.sweep(f, &out, false).Run(t.Context()), nil, &out, "Total: 0 to delete, 0 still at ward. Nothing to delete.")
}

// made returns an ID that ward made on a day of May 2026.
func made(day, n int) string {
	ms := time.Date(2026, 5, day, 8, 0, 0, 0, time.UTC).UnixMilli()
	return fmt.Sprintf("%08x-%04x-7aaa-8aaa-%012d", ms>>16, ms&0xffff, n)
}

// Ward was restored from the backup of 10 May: who registered later is unknown
// to it, and is not deleted.
func TestOldWard(t *testing.T) {
	old, oldGone, newUser, newMachine := made(1, 1), made(2, 2), made(11, 3), "machine_"+made(12, 4)
	f := newWard(t, old, made(9, 5))
	all := map[string]string{old: "a", made(9, 5): "b", oldGone: "c", newUser: "d", newMachine: "e"}
	s := &service{has: maps.Clone(all)}
	listed := []string{
		oldGone + "  deleted at ward, made 2026-05-02 08:00 UTC, would delete c",
		newUser + "  deleted at ward, made 2026-05-11 08:00 UTC after everyone whom ward has, would delete d",
		newMachine + "  deleted at ward, made 2026-05-12 08:00 UTC after everyone whom ward has, would delete e",
		"Total: 3 to delete, 2 still at ward. Nothing was deleted.",
	}
	var out strings.Builder
	for _, yes := range []bool{false, true} {
		out.Reset()
		err := s.sweep(f, &out, yes).Run(t.Context())
		check(t, err, ErrOldWard, &out, listed...)
		if !errors.Is(err, ErrIncomplete) || !strings.Contains(err.Error(), "backup") || !strings.Contains(err.Error(), "name the IDs") {
			t.Error(err)
		}
	}
	if len(s.handled) != 0 || s.finished != 0 {
		t.Fatalf("deleted %v", s.handled)
	}

	// Ward's data is up to date, and they did leave: the operator names them.
	out.Reset()
	check(t, s.sweep(f, &out, true, newUser, newMachine).Run(t.Context()), nil, &out,
		newUser+"  deleted at ward, made 2026-05-11 08:00 UTC, deleted d",
		newMachine+"  deleted at ward, made 2026-05-12 08:00 UTC, deleted e",
		"Total: 2 deleted, 0 still at ward.")
	// Then nothing keeps the others.
	out.Reset()
	check(t, s.sweep(f, &out, true).Run(t.Context()), nil, &out,
		oldGone+"  deleted at ward, made 2026-05-02 08:00 UTC, deleted c", "Total: 1 deleted, 2 still at ward.")

	// The newest is still at ward, and one who left came just before.
	f = newWard(t, old, newMachine)
	s = &service{has: maps.Clone(all)}
	out.Reset()
	if err := s.sweep(f, &out, true).Run(t.Context()); err != nil || len(s.handled) != 3 {
		t.Errorf("%v, deleted %v", err, s.handled)
	}
	// One about whom ward does not answer proves nothing.
	f.set(newMachine, with(http.StatusInternalServerError, ""))
	s = &service{has: maps.Clone(all)}
	if err := s.sweep(f, &out, true).Run(t.Context()); !errors.Is(err, ErrOldWard) || len(s.handled) != 0 {
		t.Errorf("%v, deleted %v", err, s.handled)
	}
	if !madeAt(id(1)).IsZero() || !madeAt(newUser).Equal(time.Date(2026, 5, 11, 8, 0, 0, 0, time.UTC)) {
		t.Error(madeAt(id(1)), madeAt(newUser))
	}
}

func TestUnsettled(t *testing.T) {
	f := newWard(t, id(1))
	for i, a := range []func(http.ResponseWriter){
		with(http.StatusInternalServerError, noUser), answer404("not found"), answer404(noMachine), answer404(strings.ReplaceAll(noUser, "ward.luminyra.dev", "example.com")),
		with(http.StatusUnauthorized, `{"error":"x"}`), with(http.StatusNoContent, ""),
		func(w http.ResponseWriter) {
			w.Header().Set("Location", "/v1/users/"+id(1))
			w.WriteHeader(http.StatusFound)
		},
	} {
		f.set(id(10+i), a)
	}
	f.set("machine_"+id(30), answer404(noUser))
	s := &service{has: map[string]string{id(1): "", id(2): "b", "machine_" + id(30): ""}}
	for i := range 7 {
		s.has[id(10+i)] = ""
	}
	var out strings.Builder
	err := s.sweep(f, &out, true).Run(t.Context())
	check(t, err, ErrUnsettled, &out)
	if !slices.Equal(s.handled, []string{id(2)}) || strings.Count(out.String(), "not settled, left alone: HTTP ") != 8 ||
		!strings.HasSuffix(out.String(), "Total: 1 deleted, 1 still at ward, 8 not settled.\n") {
		t.Errorf("deleted %v:\n%s", s.handled, &out)
	}

	// Ward is down: it stops before it deletes, and does not try them all.
	s.has = map[string]string{id(1): "", id(2): "b"}
	s.handled = nil
	for i := 100; i < 200; i++ {
		s.has[id(i)] = ""
		f.set(id(i), with(http.StatusBadGateway, ""))
	}
	out.Reset()
	check(t, s.sweep(f, &out, true).Run(t.Context()), ErrUnsettled, &out)
	if len(s.handled) != 0 || strings.Count(out.String(), "not settled") > maxUnsettled+1 || f.count(id(199)) != 0 {
		t.Errorf("deleted %v:\n%s", s.handled, &out)
	}
}

func TestSecondLook(t *testing.T) {
	f := newWard(t, id(1))
	s := &service{has: map[string]string{id(1): "", id(2): "b", id(3): "c", id(4): "d"}, fail: map[string]error{id(4): errors.New("database down")}}
	turn := func(then func(http.ResponseWriter)) func(http.ResponseWriter) {
		var n atomic.Int32
		return func(w http.ResponseWriter) {
			if n.Add(1) == 1 {
				answer404(noUser)(w)
				return
			}
			then(w)
		}
	}
	f.set(id(2), turn(with(200, "{}")))
	f.set(id(3), turn(with(500, "")))
	var out strings.Builder
	err := s.sweep(f, &out, true).Run(t.Context())
	check(t, err, ErrUnsettled, &out,
		id(2)+"  is at ward after all, left alone",
		id(3)+"  not settled, left alone: HTTP 500",
		id(4)+"  failed, run it again: database down",
		"Total: 0 deleted, 2 still at ward, 1 not settled, 1 failed.")
	if !strings.Contains(err.Error(), "database down") || len(s.handled) != 0 || s.finished != 1 {
		t.Errorf("%v, deleted %v, finished %d", err, s.handled, s.finished)
	}

	// Finish says so when it fails, and is called though the operator gave up.
	delete(s.fail, id(4))
	sweep := s.sweep(f, &out, true)
	ctx, cancel := context.WithCancel(t.Context())
	del := sweep.Delete
	sweep.Delete = func(ctx context.Context, id string) (string, error) { cancel(); return del(ctx, id) }
	s.has[id(8)] = "e"
	sweep.Finish = func(ctx context.Context) error {
		if ctx.Err() != nil {
			t.Error("Finish has no time")
		}
		return errors.New("cannot finish")
	}
	if err := sweep.Run(ctx); err == nil || !strings.Contains(err.Error(), "cannot finish") || len(s.handled) != 1 {
		t.Errorf("%v, deleted %v", err, s.handled)
	}
}

func TestConfirm(t *testing.T) {
	f := newWard(t, id(1))
	s := &service{has: map[string]string{id(1): "", id(2): "b"}}
	var out strings.Builder
	sweep := s.sweep(f, &out, true)
	sweep.App = id(5)
	check(t, sweep.Run(t.Context()), ErrKey, &out)
	for _, answer := range []func(http.ResponseWriter){
		with(500, ""), with(401, `{"error":"other"}`), with(204, ""), with(404, noUser),
		func(w http.ResponseWriter) {
			w.Header().Set("Location", "/v1/users/"+id(1))
			w.WriteHeader(http.StatusSeeOther)
		},
	} {
		f.set("revoke", answer)
		check(t, s.sweep(f, &out, true).Run(t.Context()), ErrUnsettled, &out)
	}
	f.Close()
	check(t, s.sweep(f, &out, true).Run(t.Context()), ErrUnsettled, &out)
	if out.Len() != 0 || len(s.handled) != 0 || f.count(id(1)) != 0 {
		t.Errorf("went on: %s", &out)
	}
	for _, c := range []Checker{{Ward: "ward:8080", App: app, Key: key}, {Ward: "https://a:b@ward", App: app, Key: key}, {Ward: f.URL, Key: key}, {Ward: f.URL, App: app}} {
		if err := c.Confirm(t.Context()); !errors.Is(err, ErrUsage) || errors.Is(err, ErrIncomplete) {
			t.Errorf("%+v: %v", c.Ward, err)
		}
		if _, err := c.Look(t.Context(), id(1)); !errors.Is(err, ErrUsage) {
			t.Error(err)
		}
	}
	if err := (Sweep{}).Run(t.Context()); !errors.Is(err, ErrUsage) {
		t.Error(err)
	}
	if state, err := (Checker{Ward: f.URL, App: app, Key: key}).Look(t.Context(), "../x"); state != Unsettled || !errors.Is(err, ErrUnsettled) {
		t.Error(state, err)
	}
}

func TestBusy(t *testing.T) {
	defer func(d time.Duration) { firstWait = d }(firstWait)
	firstWait = time.Millisecond
	f := newWard(t)
	var n atomic.Int32
	f.set(id(1), func(w http.ResponseWriter) {
		switch n.Add(1) {
		case 1:
			w.Header().Set("Retry-After", "0")
			w.WriteHeader(http.StatusTooManyRequests)
		case 2:
			w.WriteHeader(http.StatusServiceUnavailable)
		}
	})
	f.set(id(2), with(http.StatusTooManyRequests, ""))
	c := Checker{Ward: f.URL, App: app, Key: key, Client: &http.Client{Timeout: time.Second}}
	if state, err := c.Look(t.Context(), id(1)); state != Present || err != nil {
		t.Error(state, err)
	}
	if state, err := c.Look(t.Context(), id(2)); state != Unsettled || err == nil || f.count(id(2)) != attempts {
		t.Error(state, err)
	}
	f.set(id(2), func(w http.ResponseWriter) {
		w.Header().Set("Retry-After", "30")
		w.WriteHeader(http.StatusTooManyRequests)
	})
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	if _, err := c.Look(ctx, id(2)); !errors.Is(err, context.DeadlineExceeded) {
		t.Error(err)
	}
	for after, want := range map[string]time.Duration{"": 5, "3": 3 * time.Second, "-1": 0, "999999999999": maxWait, "x": 5, "Mon, 02 Jan 2006 15:04:05 GMT": 0} {
		if got := wait(after, 5); after != "999999999999" && got != want || got > maxWait {
			t.Errorf("wait(%q) = %v", after, got)
		}
	}
}

func TestArgs(t *testing.T) {
	for _, tc := range []struct {
		args, app, ids, flags string
		yes, bad              bool
	}{
		{args: "shop", app: "shop"},
		{args: "shop a b -config f -yes", app: "shop", ids: "a b", flags: "-config f", yes: true},
		{args: "shop --yes -config f", app: "shop", flags: "-config f", yes: true},
		{args: "-yes shop", flags: "shop", bad: true},
		{args: "", bad: true},
	} {
		app, ids, yes, flags, err := Args(strings.Fields(tc.args))
		if app != tc.app || strings.Join(ids, " ") != tc.ids || strings.Join(flags, " ") != tc.flags || !tc.bad && yes != tc.yes || errors.Is(err, ErrUsage) != tc.bad {
			t.Errorf("%q: %q %v %v %v %v", tc.args, app, ids, yes, flags, err)
		}
	}
}

// A key that only reads authenticates nobody at the OAuth endpoints, so ward is
// asked what it is.
func TestConfirmAKeyThatOnlyReads(t *testing.T) {
	const reader = "rk_right"
	answer := with(http.StatusOK, `{"appId":"`+app+`","readOnly":true}`)
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/v1/access/key" || r.Header.Get("Authorization") != "Bearer "+reader {
			t.Errorf("%s %s", r.Method, r.URL.Path)
		}
		answer(w)
	}))
	defer s.Close()
	c := Checker{Ward: s.URL, App: app, Key: reader}
	if err := c.Confirm(t.Context()); err != nil {
		t.Error(err)
	}
	for _, tc := range []struct {
		answer func(http.ResponseWriter)
		want   error
	}{
		{with(http.StatusOK, `{"appId":"`+id(9)+`"}`), ErrKey},
		{with(http.StatusUnauthorized, `{}`), ErrKey},
		{with(http.StatusOK, `{"appId":"`+app+`","readOnly":"bad"}`), ErrUnsettled},
		{with(http.StatusOK, `{"appId":"`+app+`","readOnly":true}`+strings.Repeat(" ", 64<<10)), ErrUnsettled},
		{with(http.StatusOK, `<html>`), ErrUnsettled},
		{with(http.StatusNotFound, `{}`), ErrUnsettled}, // a ward without such keys.
		{with(http.StatusInternalServerError, ``), ErrUnsettled},
	} {
		answer = tc.answer
		for _, confirm := range []func(context.Context) error{c.Confirm, c.ConfirmReader} {
			if err := confirm(t.Context()); !errors.Is(err, tc.want) || errors.Is(err, ErrFullKey) {
				t.Errorf("got %v, want %v", err, tc.want)
			}
		}
	}

	answer = with(http.StatusOK, `{"appId":"`+app+`","readOnly":true}`)
	if err := c.ConfirmReader(t.Context()); err != nil {
		t.Error(err)
	}
	// One that ward does not call read-only is the app's all the same.
	answer = with(http.StatusOK, `{"appId":"`+app+`","readOnly":false}`)
	if err := c.Confirm(t.Context()); err != nil {
		t.Error(err)
	}
	if err := c.ConfirmReader(t.Context()); !errors.Is(err, ErrFullKey) || !errors.Is(err, ErrKey) {
		t.Error(err)
	}
	// A full key is not even sent: the server fails the test for one.
	if err := (Checker{Ward: s.URL, App: app, Key: "sk_right"}).ConfirmReader(t.Context()); !errors.Is(err, ErrFullKey) {
		t.Error(err)
	}
	if err := (Checker{Ward: s.URL, App: app}).ConfirmReader(t.Context()); !errors.Is(err, ErrUsage) {
		t.Error(err)
	}
	s.Close()
	for _, confirm := range []func(context.Context) error{c.Confirm, c.ConfirmReader} {
		if err := confirm(t.Context()); !errors.Is(err, ErrUnsettled) || errors.Is(err, ErrKey) {
			t.Error(err)
		}
	}
}
