// Package report models what the users of an app report of one another, for
// the operator to look at.
package report

import (
	"context"
	"errors"
	"regexp"
	"strings"
	"time"
	"unicode"
	"uuid"

	"github.com/luminyra/veto"
	"github.com/luminyra/writ"
)

// The most characters there are in what a reporter adds and in an operator's
// reason.
const (
	MaxNote   = 1000
	MaxReason = 500
)

var (
	// ErrNotFound reports a case that the app does not have.
	ErrNotFound = errors.New("report: case not found")
	// ErrSettled reports a case that was settled in another way.
	ErrSettled = errors.New("report: case already settled")
)

// Report is what one user said of another.
type Report struct {
	ID         uuid.UUID
	ReporterID uuid.UUID
	// Kind is the app's word for what is wrong.
	Kind string
	Note string
	At   time.Time
}

var kindPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,31}$`)

// New returns the report of userID by reporterID, at now.
func New(userID, reporterID uuid.UUID, kind, note string, now time.Time) (Report, error) {
	note = strings.TrimSpace(strings.ReplaceAll(note, "\r\n", "\n"))
	err := veto.All(
		veto.Field("reporter_id", reporterID, veto.NewRule("SELF_REPORT", "must be another user", func(id uuid.UUID) bool { return id != userID })),
		veto.Field("kind", kind, veto.NewRule("REPORT_KIND", "must be up to 32 lowercase letters, digits, hyphens or underscores", kindPattern.MatchString)),
		veto.Field("note", note, veto.MaxRunes(MaxNote), veto.NewRule("PLAIN_TEXT", "must not contain control characters but line breaks and tabs", func(s string) bool {
			return !strings.ContainsFunc(s, func(r rune) bool { return unicode.IsControl(r) && r != '\n' && r != '\t' })
		})),
	)
	return Report{ID: uuid.NewV7(), ReporterID: reporterID, Kind: kind, Note: note, At: now}, err
}

// Case is a user of an app with the reports of them that are open together,
// or were settled together.
type Case struct {
	ID, AppID, UserID uuid.UUID
	OpenedAt, LastAt  time.Time
	// Kinds are how many reports there are of each kind, the most frequent
	// first.
	Kinds []KindCount
	// Settlement is zero while the case is open.
	Settlement Settlement
}

// KindCount is how many reports of a case are of a kind.
type KindCount struct {
	Kind  string
	Count int64
}

// Reports is how many reports the case has.
func (c *Case) Reports() int64 {
	var n int64
	for _, k := range c.Kinds {
		n += k.Count
	}
	return n
}

// Settlement is how an operator closed a case.
type Settlement struct {
	At time.Time
	// By is the operator's user, or zero for the holder of the admin token.
	By uuid.UUID
	// Upheld says whether the reports are right.
	Upheld bool
	Reason string
}

// NewSettlement returns the settlement by an operator at now. One that
// upholds the reports has a reason.
func NewSettlement(by uuid.UUID, upheld bool, reason string, now time.Time) (Settlement, error) {
	reason = strings.TrimSpace(reason)
	rules := []veto.Rule[string]{veto.MaxRunes(MaxReason), veto.Printable}
	if upheld {
		rules = append(rules, veto.Required[string])
	}
	return Settlement{At: now, By: by, Upheld: upheld, Reason: reason}, veto.Field("reason", reason, rules...)
}

// Settle closes the case, and reports whether that changed it. One settled
// in the same way stays as it is, and in the other fails with ErrSettled.
func (c *Case) Settle(s Settlement) (bool, error) {
	if c.Settlement.At.IsZero() {
		c.Settlement = s
		return true, nil
	}
	if c.Settlement.Upheld != s.Upheld {
		return false, ErrSettled
	}
	return false, nil
}

// The names of the domain events of reports, which are also the types of the
// events that announce them.
const (
	CreatedEvent = "report.created"
	SettledEvent = "report.settled"
)

// Created is the domain event of a report that was made. Its aggregate is the
// case's ID.
type Created struct {
	writ.EventMeta
	CaseID, AppID, UserID uuid.UUID
	Report                Report
}

// NewCreated returns the domain event of r, a report of the user userID of the
// app appID in the case caseID.
func NewCreated(caseID, appID, userID uuid.UUID, r Report) *Created {
	return &Created{Name: CreatedEvent, Aggregate: caseID.String(), At: r.At, CaseID: caseID, AppID: appID, UserID: userID, Report: r}
}

// Settled is the domain event of a case that was settled. Its aggregate is
// the case's ID.
type Settled struct {
	writ.EventMeta
	Case Case
}

// Settled returns the domain event of c, which was settled just now.
func (c *Case) Settled() *Settled {
	return &Settled{Name: SettledEvent, Aggregate: c.ID.String(), At: c.Settlement.At, Case: *c}
}

// Page selects cases for Repository.List, the latest opened first.
type Page struct {
	// Before is the last case of the previous page, or zero.
	Before uuid.UUID
	Limit  int
	// Settled selects the settled cases instead of the open ones.
	Settled bool
	// UserID, unless zero, selects those of the user.
	UserID uuid.UUID
}

// Repository stores cases with their reports. Both go with the accounts they
// are of.
type Repository interface {
	// Add stores r in the open case of the user in the app, which it opens if
	// there is none, and returns the case's ID. duplicate says that the
	// reporter has a report in it, which stays as it is.
	Add(ctx context.Context, appID, userID uuid.UUID, r Report) (caseID uuid.UUID, duplicate bool, err error)
	// Get returns the case of the app, or ErrNotFound.
	Get(ctx context.Context, appID, id uuid.UUID) (*Case, error)
	// List returns the cases of the app that page selects. An open case whose
	// reporters are all deleted is left out.
	List(ctx context.Context, appID uuid.UUID, page Page) ([]*Case, error)
	// Reports returns up to limit reports of the case, the latest first, from
	// after the report before, or the latest if that is zero.
	Reports(ctx context.Context, caseID, before uuid.UUID, limit int) ([]Report, error)
	// Settle closes the case of the app as Case.Settle does, in the
	// transaction of ctx, and reports whether that changed it.
	Settle(ctx context.Context, appID, id uuid.UUID, s Settlement) (c *Case, changed bool, err error)
}
