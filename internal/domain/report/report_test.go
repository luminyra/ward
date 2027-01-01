package report_test

import (
	"errors"
	"strings"
	"testing"
	"time"
	"uuid"

	"github.com/luminyra/veto"
	"github.com/luminyra/ward/internal/domain/report"
)

var now = time.Date(2026, 12, 20, 8, 0, 0, 0, time.UTC)

func reasons(err error) string {
	ve, ok := errors.AsType[*veto.Error](err)
	if !ok {
		return ""
	}
	var out []string
	for _, v := range ve.Violations {
		out = append(out, v.Field+" "+v.Reason)
	}
	return strings.Join(out, ", ")
}

func TestNew(t *testing.T) {
	ann, bo := uuid.NewV7(), uuid.NewV7()
	r, err := report.New(ann, bo, "spam", " two\r\nlines ", now)
	if err != nil || r.Note != "two\nlines" || r.ReporterID != bo || r.Kind != "spam" || !r.At.Equal(now) || r.ID == (uuid.UUID{}) {
		t.Fatalf("%+v, %v", r, err)
	}
	for want, x := range map[string]struct {
		by         uuid.UUID
		kind, note string
	}{
		"reporter_id SELF_REPORT":                   {ann, "spam", ""},
		"kind REPORT_KIND":                          {bo, "", ""},
		"kind REPORT_KIND, note TOO_LONG":           {bo, "Spam!", strings.Repeat("x", report.MaxNote+1)},
		"note PLAIN_TEXT":                           {bo, "spam", "a\x00b"},
		"reporter_id SELF_REPORT, kind REPORT_KIND": {ann, strings.Repeat("x", 33), ""},
	} {
		if _, err := report.New(ann, x.by, x.kind, x.note, now); reasons(err) != want {
			t.Errorf("got %q, want %q", reasons(err), want)
		}
	}
}

func TestSettle(t *testing.T) {
	c := &report.Case{ID: uuid.NewV7(), Kinds: []report.KindCount{{Kind: "spam", Count: 2}, {Kind: "other", Count: 1}}}
	if _, err := report.NewSettlement(uuid.UUID{}, true, " ", now); reasons(err) != "reason REQUIRED" {
		t.Errorf("upheld without a reason: %v", err)
	}
	dismissed, err := report.NewSettlement(uuid.UUID{}, false, "", now)
	if err != nil {
		t.Fatal(err)
	}
	if changed, err := c.Settle(dismissed); err != nil || !changed {
		t.Fatal(changed, err)
	}
	again := dismissed
	again.At, again.Reason = now.Add(time.Hour), "later"
	if changed, err := c.Settle(again); err != nil || changed || c.Settlement != dismissed {
		t.Errorf("again: %v, %v, %+v", changed, err, c.Settlement)
	}
	if _, err := c.Settle(report.Settlement{At: now, Upheld: true, Reason: "r"}); !errors.Is(err, report.ErrSettled) {
		t.Errorf("the other way: %v", err)
	}
	if e := c.Settled(); e.Name != "report.settled" || e.Aggregate != c.ID.String() || !e.At.Equal(now) || e.Case.Reports() != 3 {
		t.Errorf("event: %+v", e)
	}
}
