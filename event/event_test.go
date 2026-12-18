package event_test

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/luminyra/ward/event"
)

func TestMatches(t *testing.T) {
	for _, c := range []struct {
		t       event.Type
		pattern string
		want    bool
	}{
		{event.SessionEnded, "session.ended", true},
		{event.SessionEnded, "session.*", true},
		{event.SessionPushTokensChanged, "session.*", true},
		{event.SessionEnded, "*", true},
		{event.SessionEnded, "user.*", false},
		{event.SessionEnded, "session", false},
		{event.SessionEnded, "session.ende", false},
		{event.UserCreated, "", false},
	} {
		if got := c.t.Matches(c.pattern); got != c.want {
			t.Errorf("%s matches %q: %v", c.t, c.pattern, got)
		}
	}
	if !event.UserDeleted.MatchesAny(nil) {
		t.Error("no pattern takes no type")
	}
	if !event.UserDeleted.MatchesAny([]string{"session.*", "user.deleted"}) || event.UserDeleted.MatchesAny([]string{"session.*"}) {
		t.Error("MatchesAny")
	}
}

func TestSubject(t *testing.T) {
	if got := event.Subject("", event.SessionEnded); got != "ward.events.session.ended" {
		t.Errorf("default prefix: %s", got)
	}
	if got := event.Subject("acme.ward", event.UserCreated); got != "acme.ward.user.created" {
		t.Errorf("prefix: %s", got)
	}
	if len(event.Types) != 8 {
		t.Errorf("types: %v", event.Types)
	}
}

func TestMachines(t *testing.T) {
	if !event.MachineDeleted.Matches("machine.*") || event.MachineDeleted.Matches("user.*") {
		t.Error("machine types")
	}
	if !event.IsMachine("machine_0193a4c2-7d1e-7c3a-9b1f-2a3b4c5d6e7f") || event.IsMachine("0193a4c2-7d1e-7c3a-9b1f-2a3b4c5d6e7f") {
		t.Error("IsMachine")
	}
	body, err := json.Marshal(event.MachineData{AppID: "app", Machine: event.Machine{MachineID: "machine_1", Kind: "agent", DisplayName: "Helper", Disabled: true}})
	if err != nil {
		t.Fatal(err)
	}
	want := `{"appId":"app","machine":{"machineId":"machine_1","kind":"agent","displayName":"Helper","ownerUserId":"","organizationId":"","disabled":true}}`
	if string(body) != want {
		t.Errorf("body:\n%s\nwant\n%s", body, want)
	}
}

func TestMessageJSON(t *testing.T) {
	at := time.Date(2026, 12, 15, 8, 0, 0, 0, time.UTC)
	body, err := json.Marshal(event.Message[event.SessionData]{
		ID: "evt_1", Type: event.SessionEnded, Timestamp: at,
		Data: event.SessionData{AppID: "app", UserID: "u", SessionID: "s", Reason: event.ReasonLogout, EndTime: at},
	})
	if err != nil {
		t.Fatal(err)
	}
	want := `{"type":"session.ended","timestamp":"2026-12-15T08:00:00Z","data":{"appId":"app","userId":"u","sessionId":"s","reason":"logout","endTime":"2026-12-15T08:00:00Z","device":{"deviceId":"","platform":"","name":"","model":"","appVersion":""}}}`
	if string(body) != want {
		t.Errorf("body:\n%s\nwant\n%s", body, want)
	}
}
