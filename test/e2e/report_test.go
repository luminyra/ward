//go:build integration

package e2e

import (
	"net/http"
	"slices"
	"testing"
	"time"
	"uuid"

	"github.com/luminyra/cask"
	"github.com/luminyra/cask/casktest"
	"github.com/luminyra/cask/postgres"
)

// Users report one another through their app's backend, and the operator
// settles the reports, disables who was reported for a time, and the app hears
// of it.
func TestReportsOfUsers(t *testing.T) {
	t.Parallel()
	dsn := casktest.URL(t, "WARD_TEST_DATABASE_URL")
	h := startReplica(t, issuer, dsn)
	c := h.c
	shop, blog := newClient(t, h, "Shop", ""), newClient(t, h, "Blog", "")
	db, err := cask.Open(postgres.Driver, cask.PoolConfig{URL: dsn}, cask.Config{Dialect: cask.Postgres})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	path := "/v1/apps/" + shop.id
	call := func(method, at string, header map[string]string, body string) map[string]any {
		t.Helper()
		r := c.do(method, at, header, body)
		if r.status != http.StatusOK {
			t.Fatalf("%s %s: %d %v", method, at, r.status, r.body)
		}
		return r.body
	}
	user := func(app, name string) string {
		t.Helper()
		id, _ := call("POST", "/v1/apps/"+app+"/users", admin(), `{"email":"`+name+`@example.test","password":"`+password+`"}`)["userId"].(string)
		return id
	}
	ada, bo, cy, other := user(shop.id, "ada"), user(shop.id, "bo"), user(shop.id, "cy"), user(blog.id, "dee")
	key, _ := call("POST", path+"/secretKeys", admin(), "{}")["secret"].(string)
	backend := map[string]string{"Authorization": "Bearer " + key}

	report := func(of, by, kind string) response {
		return c.do("POST", "/v1/users/"+of+":report", backend, `{"reporterId":"`+by+`","kind":"`+kind+`","note":"note of `+kind+`"}`)
	}
	for what, x := range map[string]struct {
		r    response
		want int
	}{
		"oneself":                 {report(ada, ada, "spam"), http.StatusBadRequest},
		"no kind":                 {report(ada, bo, ""), http.StatusBadRequest},
		"another app's user":      {report(other, bo, "spam"), http.StatusNotFound},
		"by another app's":        {report(ada, other, "spam"), http.StatusNotFound},
		"nobody":                  {report(uuid.NewV7().String(), bo, "spam"), http.StatusNotFound},
		"no ID":                   {report("ada", bo, "spam"), http.StatusNotFound},
		"without a key":           {c.do("POST", "/v1/users/"+ada+":report", nil, "{}"), http.StatusUnauthorized},
		"cases, for a backend":    {c.do("GET", path+"/reportCases", backend, ""), http.StatusForbidden},
		"cases of no app":         {c.do("GET", "/v1/apps/"+uuid.NewV7().String()+"/reportCases", admin(), ""), http.StatusNotFound},
		"a case there is none of": {c.do("GET", path+"/reportCases/"+uuid.NewV7().String(), admin(), ""), http.StatusNotFound},
	} {
		if x.r.status != x.want {
			t.Errorf("%s: %d %v", what, x.r.status, x.r.body)
		}
	}

	first := report(ada, bo, "spam")
	caseID, _ := first.body["caseId"].(string)
	if first.status != http.StatusOK || caseID == "" || first.body["duplicate"] == true {
		t.Fatalf("a report: %d %v", first.status, first.body)
	}
	if r := report(ada, bo, "harassment"); r.body["caseId"] != caseID || r.body["duplicate"] != true {
		t.Errorf("again: %v", r.body)
	}
	if r := report(ada, cy, "harassment"); r.body["caseId"] != caseID || r.body["duplicate"] == true {
		t.Errorf("another reporter: %v", r.body)
	}
	boCase := report(bo, cy, "spam").body["caseId"]

	cases := func(query string) []any {
		t.Helper()
		all, _ := call("GET", path+"/reportCases"+query, admin(), "")["cases"].([]any)
		return all
	}
	open := cases("")
	if len(open) != 2 || open[0].(map[string]any)["caseId"] != boCase || open[1].(map[string]any)["reportCount"] != "2" ||
		open[1].(map[string]any)["user"].(map[string]any)["email"] != "ada@example.test" {
		t.Fatalf("open: %v", open)
	}
	page := call("GET", path+"/reportCases?pageSize=1", admin(), "")
	if next := cases("?pageSize=1&pageToken=" + page["nextPageToken"].(string)); len(next) != 1 || next[0].(map[string]any)["caseId"] != caseID {
		t.Errorf("the next page: %v", next)
	}
	if of := cases("?userId=" + ada); len(of) != 1 || of[0].(map[string]any)["caseId"] != caseID {
		t.Errorf("ada's: %v", of)
	}
	if got, _ := call("GET", "/v1/apps/"+blog.id+"/reportCases", admin(), "")["cases"].([]any); len(got) != 0 {
		t.Errorf("another app's: %v", got)
	}
	said, _ := call("GET", path+"/reportCases/"+caseID+"/reports", admin(), "")["reports"].([]any)
	if len(said) != 2 || said[0].(map[string]any)["note"] != "note of harassment" || said[1].(map[string]any)["reporter"].(map[string]any)["userId"] != bo {
		t.Fatalf("reports: %v", said)
	}

	settle := func(body string) response { return c.do("POST", path+"/reportCases/"+caseID+":settle", admin(), body) }
	if r := settle(`{"upheld":true}`); r.status != http.StatusBadRequest {
		t.Errorf("without a reason: %d %v", r.status, r.body)
	}
	for range 2 {
		if r := settle(`{"upheld":true,"reason":"rule 1"}`); r.status != http.StatusOK || r.body["upheld"] != true || r.body["settleTime"] == nil || r.body["reason"] != "rule 1" {
			t.Fatalf("settle: %d %v", r.status, r.body)
		}
	}
	if r := settle(`{}`); reason(r) != "REPORT_CASE_SETTLED" {
		t.Errorf("the other way: %d %v", r.status, r.body)
	}
	if got := cases("?settled=true"); len(got) != 1 || got[0].(map[string]any)["caseId"] != caseID {
		t.Errorf("settled: %v", got)
	}
	if r := report(ada, bo, "spam"); r.body["caseId"] == caseID || r.body["duplicate"] == true {
		t.Errorf("after it was settled: %v", r.body)
	}

	// Disabled for a time, which the backend reads, and enabled by itself.
	end := time.Now().Add(time.Hour).UTC().Truncate(time.Second).Format(time.RFC3339)
	if r := c.do("POST", path+"/users/"+ada+":disable", admin(), `{"endTime":"2020-01-01T00:00:00Z"}`); r.status != http.StatusBadRequest {
		t.Errorf("an end in the past: %d", r.status)
	}
	call("POST", path+"/users/"+ada+":disable", admin(), `{"reason":"rule 1","endTime":"`+end+`"}`)
	if u := call("GET", "/v1/users/"+ada, backend, ""); u["disabled"] != true || u["disableReason"] != "rule 1" || u["disableEndTime"] != end {
		t.Errorf("disabled: %v", u)
	}
	if _, err := db.Pool().ExecContext(t.Context(), `UPDATE users SET disabled_until = now() WHERE id = $1`, ada); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(90 * time.Second)
	for call("GET", "/v1/users/"+ada, backend, "")["disabled"] == true {
		if time.Now().After(deadline) {
			t.Fatal("never enabled")
		}
		time.Sleep(time.Second)
	}
	if u := call("GET", "/v1/users/"+ada, backend, ""); u["disableReason"] != "" && u["disableReason"] != nil || u["disableEndTime"] != nil {
		t.Errorf("enabled: %v", u)
	}

	// Reports go with who made them, and a case nobody is left in is not
	// listed. A case goes with its user.
	call("POST", path+"/users/"+cy+":delete", admin(), "{}")
	if got := cases(""); len(got) != 1 || got[0].(map[string]any)["user"].(map[string]any)["userId"] != ada {
		t.Errorf("after a reporter left: %v", got)
	}
	call("POST", path+"/users/"+ada+":delete", admin(), "{}")
	if got := slices.Concat(cases(""), cases("?settled=true")); len(got) != 0 {
		t.Errorf("after ada left: %v", got)
	}
}
