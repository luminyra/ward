package leavers

import (
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"sync"
	"time"
)

// ErrUnknown is what Sweep.Describe returns of an ID that the service has no
// record of. Nothing is deleted, or noted down, for it.
var ErrUnknown = errors.New("no record of this ID")

const (
	workers      = 8
	maxUnsettled = 20
)

// Sweep looks for those whom ward deleted among the users and machines that a
// service has of one app. The functions are called one at a time.
type Sweep struct {
	Checker
	// IDs are those that the operator named. None looks at all of Known.
	IDs []string
	// Known returns the IDs of all users and machines of the app that the
	// service has something of, without those it has already handled as
	// deleted.
	Known func(ctx context.Context) ([]string, error)
	// Describe says in a few words what would be deleted of an ID that ward
	// deleted, or returns ErrUnknown when the service has no record of it. One
	// that was handled already may be described again, to be deleted again.
	Describe func(ctx context.Context, id string) (string, error)
	// Delete does what the event would have done and says in a few words what
	// it deleted. It must be safe to repeat. The others go on when it fails.
	Delete func(ctx context.Context, id string) (string, error)
	// Finish, unless nil, is called once after the last Delete, whether or not
	// something else failed: for what is better done once for all of them.
	Finish func(ctx context.Context) error
	// Yes deletes. Without it Run only says what it would delete.
	Yes bool
	// Out receives a line for each ID that ward deleted or did not settle, and
	// for each that the operator named, and the sum in the last line.
	Out io.Writer
}

// answer is what ward said of an ID; asked is false when it was not asked.
type answer struct {
	id    string
	state State
	err   error
	asked bool
}

// Run looks, and deletes with Yes. The error matches [ErrIncomplete] when
// somebody was left unsettled or it stopped before it deleted anything, and
// [ErrUsage] when s is not set up to run.
func (s Sweep) Run(ctx context.Context) error {
	if err := s.validate(); err != nil {
		return err
	}
	if err := s.Confirm(ctx); err != nil {
		return err
	}
	named := len(s.IDs) > 0
	ids := s.IDs
	if !named {
		var err error
		if ids, err = s.Known(ctx); err != nil {
			return err
		}
	}
	t := tally{s: s, named: named}
	ids = t.onlyWards(ids)
	answers := s.look(ctx, ids, false)
	if err := ctx.Err(); err != nil {
		return err
	}
	var gone []string
	var newest time.Time // of those whom ward has
	for _, a := range answers {
		switch {
		case !a.asked:
		case a.state == Present:
			t.present++
			if made := madeAt(a.id); made.After(newest) {
				newest = made
			}
			if named {
				t.line(a.id, "is still at ward, left alone")
			}
		case a.state == Deleted:
			gone = append(gone, a.id)
		default:
			t.unsettle(a.id, a.err)
		}
	}
	if t.unsettled >= maxUnsettled {
		return t.stop(fmt.Errorf("%w about %d IDs; nothing was deleted", ErrUnsettled, t.unsettled))
	}
	if len(gone) > 0 && t.present == 0 {
		found, err := s.anybodyElse(ctx, ids)
		if err != nil {
			return err
		}
		if !found {
			return t.stop(fmt.Errorf("%w; nothing was deleted", ErrNobody))
		}
	}
	if !named && slices.ContainsFunc(gone, func(id string) bool { return madeAt(id).After(newest) }) {
		// The rest is only listed, for the operator to compare and to name.
		s.Yes, t.s.Yes = false, false
		t.newest = newest
		if err := s.delete(ctx, &t, gone); err != nil {
			return err
		}
		return t.stop(fmt.Errorf("%w, such as a backup; nothing was deleted. If ward's data is up to date, name the IDs that are to be deleted", ErrOldWard))
	}
	if err := s.delete(ctx, &t, gone); err != nil {
		return err
	}
	return t.end()
}

// anybodyElse reports whether ward has somebody of the app whom the operator
// did not name.
func (s Sweep) anybodyElse(ctx context.Context, but []string) (bool, error) {
	if len(s.IDs) == 0 {
		return false, nil // all were asked about.
	}
	known, err := s.Known(ctx)
	if err != nil {
		return false, err
	}
	known = slices.DeleteFunc(unique(known), func(id string) bool { return !IsID(id) || slices.Contains(but, id) })
	for _, a := range s.look(ctx, known, true) {
		if a.state == Present {
			return true, nil
		}
	}
	return false, ctx.Err()
}

// delete goes through those whom ward deleted, and asks about each once more
// before it deletes.
func (s Sweep) delete(ctx context.Context, t *tally, gone []string) error {
	for _, id := range gone {
		what, err := s.Describe(ctx, id)
		switch {
		case errors.Is(err, ErrUnknown):
			t.unknown++
			if t.named {
				t.line(id, "no record of it, or handled before; skipped")
			}
			continue
		case err != nil && ctx.Err() == nil && s.Yes:
			t.fail(id, err)
			continue
		case err != nil:
			return errors.Join(err, s.finish(ctx, t))
		case !s.Yes:
			t.deleted++
			t.line(id, t.gone(id)+", would delete "+what)
			continue
		}
		state, err := s.Look(ctx, id)
		if ctx.Err() != nil {
			return errors.Join(ctx.Err(), s.finish(ctx, t))
		}
		if state == Present {
			t.present++
			t.line(id, "is at ward after all, left alone")
			continue
		}
		if state != Deleted {
			if t.unsettle(id, err); t.unsettled >= maxUnsettled {
				break
			}
			continue
		}
		t.tried = true
		if what, err = s.Delete(ctx, id); err != nil {
			t.fail(id, err)
			continue
		}
		t.deleted++
		t.line(id, t.gone(id)+", deleted "+what)
	}
	return s.finish(ctx, t)
}

// finish calls Finish if something was, or may have been, deleted.
func (s Sweep) finish(ctx context.Context, t *tally) error {
	if !t.tried || s.Finish == nil {
		return nil
	}
	// What Delete began is ended also when the operator gives up.
	if err := s.Finish(context.WithoutCancel(ctx)); err != nil {
		return fmt.Errorf("finish: %w", err)
	}
	return nil
}

// look asks ward about ids, a few at a time, in the order of ids. It stops
// when too many are unsettled, and with one, once somebody is present.
func (s Sweep) look(ctx context.Context, ids []string, one bool) []answer {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	out := make([]answer, len(ids))
	var (
		wg        sync.WaitGroup
		mu        sync.Mutex
		next      int
		unsettled int
		done      bool
	)
	for range min(workers, len(ids)) {
		wg.Go(func() {
			for {
				mu.Lock()
				i := next
				next++
				stop := done || i >= len(ids)
				mu.Unlock()
				if stop {
					return
				}
				state, err := s.Look(ctx, ids[i])
				mu.Lock()
				// What is cut off by the end of the search says nothing.
				if !done {
					out[i] = answer{ids[i], state, err, true}
					if state == Unsettled {
						unsettled++
					}
					done = unsettled >= maxUnsettled || one && state == Present || ctx.Err() != nil
					if done {
						cancel()
					}
				}
				mu.Unlock()
			}
		})
	}
	wg.Wait()
	return out
}

func (s Sweep) validate() error {
	if s.Known == nil || s.Describe == nil || s.Delete == nil || s.Out == nil {
		return fmt.Errorf("%w: a Sweep needs Known, Describe, Delete and Out", ErrUsage)
	}
	return s.Checker.validate()
}

// unique drops repeated IDs, and keeps the order.
func unique(ids []string) []string {
	seen := make(map[string]bool, len(ids))
	out := make([]string, 0, len(ids))
	for _, id := range ids {
		if !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	return out
}

// tally counts, and writes the lines.
type tally struct {
	s                                             Sweep
	named, tried                                  bool
	deleted, present, unsettled, unknown, foreign int
	failed                                        int
	failures                                      []error
	write                                         error
	// newest is when the last of those whom ward has was made, set when
	// somebody whom it does not have came later.
	newest time.Time
}

// gone says that ward does not have id, and when it made it.
func (t *tally) gone(id string) string {
	made := madeAt(id)
	if made.IsZero() {
		return "deleted at ward"
	}
	what := "deleted at ward, made " + made.Format("2006-01-02 15:04 UTC")
	if !t.newest.IsZero() && made.After(t.newest) {
		what += " after everyone whom ward has"
	}
	return what
}

// onlyWards drops the IDs that ward did not make.
func (t *tally) onlyWards(ids []string) []string {
	return slices.DeleteFunc(unique(ids), func(id string) bool {
		if IsID(id) {
			return false
		}
		t.foreign++
		if t.named {
			t.line(fmt.Sprintf("%q", id), "is not an ID of ward's, skipped")
		}
		return true
	})
}

func (t *tally) line(id, what string) { t.print(id + "  " + what) }

func (t *tally) print(line string) {
	if _, err := fmt.Fprintln(t.s.Out, line); err != nil && t.write == nil {
		t.write = err
	}
}

func (t *tally) unsettle(id string, err error) {
	t.unsettled++
	t.line(id, "not settled, left alone: "+strings.TrimPrefix(err.Error(), ErrUnsettled.Error()+": "))
}

func (t *tally) fail(id string, err error) {
	t.failed++
	t.failures = append(t.failures, fmt.Errorf("%s: %w", id, err))
	t.line(id, "failed, run it again: "+err.Error())
}

func (t *tally) stop(err error) error {
	t.sum("Nothing was deleted.")
	return errors.Join(err, t.write)
}

func (t *tally) end() error {
	switch {
	case t.s.Yes:
		t.sum("")
	case t.deleted > 0:
		t.sum("Nothing was changed: run it again with -yes to delete.")
	default:
		t.sum("Nothing to delete.")
	}
	var err error
	if t.unsettled > 0 {
		err = fmt.Errorf("%w about %d IDs; run it again", ErrUnsettled, t.unsettled)
	}
	if t.failed > 0 {
		err = errors.Join(err, fmt.Errorf("%w: %w", ErrIncomplete, errors.Join(t.failures...)))
	}
	return errors.Join(err, t.write)
}

// sum writes the last line. It leaves out what there is none of, but for the
// first two.
func (t *tally) sum(then string) {
	first := "to delete"
	if t.s.Yes {
		first = "deleted"
	}
	parts := []string{fmt.Sprintf("%d %s", t.deleted, first), fmt.Sprintf("%d still at ward", t.present)}
	for _, p := range []struct {
		n    int
		what string
	}{{t.unsettled, "not settled"}, {t.failed, "failed"}, {t.unknown, "without a record"}, {t.foreign, "not IDs of ward's"}} {
		if p.n > 0 {
			parts = append(parts, fmt.Sprintf("%d %s", p.n, p.what))
		}
	}
	t.print(strings.TrimSpace("Total: " + strings.Join(parts, ", ") + ". " + then))
}
