package apps

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"sync"

	"github.com/luminyra/ward/sdk/go/leavers"
)

// sweepChecks is at how many checks in a row an app must be missing at ward
// before it is removed.
const sweepChecks = 24

// ErrMostGone says that ward does not have most of the apps that it was asked
// about, or not the Sweep.Witness, so that it may be the wrong ward, or one that
// lost its data. Nothing was removed.
var ErrMostGone = errors.New("ward does not have most of the apps, or not the one that it must have: it may be the wrong ward, or run on old data; nothing was removed")

// Sweep finds the apps that ward deleted without the service hearing of it, as
// when it was down for longer than ward's stream keeps events, and has the service
// remove what it keeps of them. Have Run called every hour, on each replica,
// besides [Directory.WhenDeleted].
//
// A wrong answer would delete an app that is still there, so it is careful:
//
//   - An app is missing only when ward answered and left it out. While ward does
//     not answer, or refuses to, nothing counts.
//   - Only an ID that ward makes, a UUID in lower case, can be missing.
//   - When most of the apps are missing, or the Witness is, it removes none and
//     fails with [ErrMostGone], every time until somebody looked into it.
//   - An app must be missing at 24 checks in a row, a day of them. The first
//     is logged at warn, so that there is time to step in. The count starts again
//     with the process.
//   - Ward is asked once more right before each removal.
//
// Set the fields before the first call.
type Sweep struct {
	Directory *Directory
	// Witness, when set, is an app that ward must have, such as the one that the
	// service's operators sign in to. It is never removed. Without one, a service
	// of a single app cannot tell its deletion from a wrong ward.
	Witness string
	// Apps returns the IDs of the apps that the service has, those that are turned
	// off too, but none of which it keeps something although Remove is done with it.
	Apps func(ctx context.Context) ([]string, error)
	// Begun, when set, returns the apps whose removal has begun lately and may not
	// have come to its end, for a Remove that is cut short and after which Apps no
	// longer has the app. Each is removed again once per process, without the wait.
	Begun func(ctx context.Context) ([]string, error)
	// Remove is what the service has WhenDeleted call. It must be safe to repeat,
	// also while another replica does the same.
	Remove func(ctx context.Context, app string) error
	// Logger is slog.Default when nil.
	Logger *slog.Logger

	mu      sync.Mutex
	missing map[string]int  // at how many checks in a row.
	ended   map[string]bool // those of Begun that are done with.
}

// Run checks the apps once. It goes on with the others when one cannot be
// removed, which the next check tries again. It also logs what it returns, since a
// scheduler with an observer keeps no more of a failure than its number.
func (s *Sweep) Run(ctx context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	err := s.run(ctx)
	if err != nil && ctx.Err() == nil {
		level := slog.LevelWarn
		if errors.Is(err, ErrMostGone) {
			level = slog.LevelError
		}
		s.logger().Log(ctx, level, "looking for apps that ward deleted failed", slog.Any("error", err))
	}
	return err
}

func (s *Sweep) run(ctx context.Context) error {
	if s.Directory == nil || s.Directory.URL == "" {
		return errors.New("without ward's address nobody can tell which apps it deleted")
	}
	var errs []error
	if s.Begun != nil {
		begun, err := s.Begun(ctx)
		if err != nil {
			errs = append(errs, err)
		}
		for _, app := range begun {
			if s.ended[app] {
				continue
			}
			if err := s.remove(ctx, app); err != nil {
				errs = append(errs, err)
				continue
			}
			if s.ended == nil {
				s.ended = map[string]bool{}
			}
			s.ended[app] = true
		}
	}
	return errors.Join(append(errs, s.check(ctx))...)
}

func (s *Sweep) check(ctx context.Context) error {
	apps, err := s.Apps(ctx)
	if err != nil {
		return err
	}
	apps = slices.DeleteFunc(slices.Compact(slices.Sorted(slices.Values(apps))), func(id string) bool { return id == s.Witness || !leavers.IsID(id) })
	if len(apps) == 0 {
		clear(s.missing)
		return nil
	}
	ask := apps
	if s.Witness != "" {
		ask = append(slices.Clone(apps), s.Witness)
	}
	found, err := s.Directory.ask(ctx, ask)
	if err != nil {
		return fmt.Errorf("asking ward which apps it has: %w", err)
	}
	var gone []string
	for _, app := range ask {
		if _, ok := found[app]; !ok {
			gone = append(gone, app)
		}
	}
	if s.Witness != "" && slices.Contains(gone, s.Witness) || 2*len(gone) > len(ask) {
		return fmt.Errorf("%w: it was asked about %d, and does not have %s", ErrMostGone, len(ask), strings.Join(gone, ", "))
	}
	missing := make(map[string]int, len(gone))
	var errs []error
	for _, app := range gone {
		missing[app] = s.missing[app] + 1
		if missing[app] == 1 {
			s.logger().WarnContext(ctx, "ward does not have an app, whose deletion was not heard of; what is kept of it goes if ward still does not have it after a day of checks",
				slog.String("app", app))
		}
	}
	s.missing = missing
	for _, app := range gone {
		if missing[app] >= sweepChecks {
			errs = append(errs, s.remove(ctx, app))
		}
	}
	return errors.Join(errs...)
}

// remove removes an app that ward, asked once more, does not have.
func (s *Sweep) remove(ctx context.Context, app string) error {
	if app == s.Witness {
		return nil
	}
	has, err := s.Directory.Has(ctx, app)
	if err != nil {
		return fmt.Errorf("asking ward whether it deleted the app %s: %w", app, err)
	}
	if has {
		delete(s.missing, app)
		return nil
	}
	if err := s.Remove(ctx, app); err != nil {
		return fmt.Errorf("removing the app %s, which ward deleted: %w", app, err)
	}
	delete(s.missing, app)
	s.logger().InfoContext(ctx, "removed what was kept of an app that ward deleted", slog.String("app", app))
	return nil
}

func (s *Sweep) logger() *slog.Logger { return cmp.Or(s.Logger, slog.Default()) }
