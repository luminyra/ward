package ward_test

import (
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/luminyra/seal"
	ward "github.com/luminyra/ward/sdk/go"
)

func TestEnded(t *testing.T) {
	now := time.Date(2026, 1, 2, 3, 0, 0, 0, time.UTC)
	e := &ward.Ended{TTL: 10 * time.Minute, Now: func() time.Time { return now }}
	tell := func(typ string, at time.Time, data string) {
		t.Helper()
		body := fmt.Sprintf(`{"type":%q,"timestamp":%q,"data":{"appId":"shop",%s}}`, typ, at.Format(time.RFC3339Nano), data)
		if err := e.Events().Handle(t.Context(), "evt", []byte(body)); err != nil {
			t.Fatal(err)
		}
	}
	check := func(what string, id ward.Identity, ended bool) {
		t.Helper()
		if err := e.Check(id); ended != errors.Is(err, ward.ErrEnded) || ended != errors.Is(err, seal.ErrUnauthenticated) {
			t.Fatalf("%s: %v", what, err)
		}
	}
	ada, bob := ward.Identity{AppID: "shop", UserID: "ada", SessionID: "s1"}, ward.Identity{AppID: "shop", UserID: "bob", SessionID: "s9"}
	check("before anything", ada, false)
	check("nobody", ward.Identity{}, false)

	tell("session.ended", now, `"userId":"ada","sessionId":"s1"`)
	check("the session that ended", ada, true)
	check("another session of hers", ward.Identity{AppID: "shop", UserID: "ada", SessionID: "s2"}, false)
	check("that session at another app", ward.Identity{AppID: "blog", UserID: "ada", SessionID: "s1"}, false)

	// Disabled, and enabled again, told in the wrong order.
	tell("user.updated", now, `"user":{"userId":"bob","disabled":true}`)
	check("disabled", bob, true)
	tell("user.updated", now.Add(-time.Second), `"user":{"userId":"bob"}`)
	check("an older event", bob, true)
	now = now.Add(time.Minute)
	tell("user.updated", now, `"user":{"userId":"bob"}`)
	check("enabled again", bob, false)
	tell("user.updated", now.Add(-time.Minute), `"user":{"userId":"bob","disabled":true}`)
	check("disabled, told again late", bob, false)

	agent := ward.Identity{AppID: "shop", UserID: "machine_1"}
	tell("machine.deleted", now, `"userId":"machine_1","machine":{"machineId":"machine_1"}`)
	check("a deleted machine", agent, true)
	tell("user.deleted", now, `"user":{"userId":"cid"}`)
	check("a deleted user", ward.Identity{AppID: "shop", UserID: "cid", SessionID: "s3"}, true)

	// Forgotten once no token from before is left.
	now = now.Add(9*time.Minute + time.Second)
	check("eleven minutes on", ada, false)
	check("ten minutes on", agent, true)
	now = now.Add(time.Minute)
	check("the machine, later", agent, false)
	tell("session.ended", now.Add(-time.Hour), `"userId":"ada","sessionId":"s4"`)
	check("long ago", ward.Identity{AppID: "shop", UserID: "ada", SessionID: "s4"}, false)
	if got := e.Since(); !got.Equal(now.Add(-10 * time.Minute)) {
		t.Fatal(got)
	}
	if err := (*ward.Ended)(nil).Check(ada); err != nil {
		t.Fatal(err)
	}
	if d := time.Since(new(ward.Ended).Since()); d < 15*time.Minute || d > 17*time.Minute {
		t.Fatal(d)
	}
}

// A deleted app takes everyone's tokens along, as nobody of it gets an event
// of their own.
func TestEndedApp(t *testing.T) {
	now := time.Date(2026, 1, 2, 3, 0, 0, 0, time.UTC)
	e := &ward.Ended{TTL: 10 * time.Minute, Now: func() time.Time { return now }}
	ada, agent := ward.Identity{AppID: "shop", UserID: "ada", SessionID: "s1"}, ward.Identity{AppID: "shop", UserID: "machine_1"}
	if err := errors.Join(e.Check(ada), e.Check(agent)); err != nil {
		t.Fatal(err)
	}
	for _, data := range []string{`{}`, `{"appId":"shop"}`} {
		body := fmt.Sprintf(`{"type":"app.deleted","timestamp":%q,"data":%s}`, now.Format(time.RFC3339Nano), data)
		if err := e.Events().Handle(t.Context(), "evt", []byte(body)); err != nil {
			t.Fatal(err)
		}
	}
	for _, id := range []ward.Identity{ada, agent} {
		if err := e.Check(id); !errors.Is(err, ward.ErrEnded) {
			t.Errorf("%s of a deleted app: %v", id.UserID, err)
		}
	}
	if err := errors.Join(e.Check(ward.Identity{AppID: "blog", UserID: "ada", SessionID: "s1"}), e.Check(ward.Identity{})); err != nil {
		t.Errorf("others: %v", err)
	}
	now = now.Add(10 * time.Minute)
	if err := e.Check(ada); err != nil {
		t.Errorf("once no token from before is left: %v", err)
	}
}
