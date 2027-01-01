package event_test

import (
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/luminyra/ward/event"
)

func TestSubject(t *testing.T) {
	const app = "0193a4c2-7d1e-7c3a-9b1f-2a3b4c5d6e7f"
	for _, c := range []struct{ got, want string }{
		{event.Subject("", app, event.SessionEnded), "ward.events." + app + ".session.ended"},
		{event.Subject("acme.ward", app, event.UserCreated), "acme.ward." + app + ".user.created"},
		{event.Subjects("", app), "ward.events." + app + ".>"},
		{event.Subjects("acme.ward", ""), "acme.ward.>"},
		{event.Filter("", "", string(event.UserDeleted)), "ward.events.*.user.deleted"},
		{event.Filter("acme.ward", app, "session.>"), "acme.ward." + app + ".session.>"},
	} {
		if c.got != c.want {
			t.Errorf("got %s, want %s", c.got, c.want)
		}
	}
	if len(event.Types) != 11 {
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
	body, err := json.Marshal(event.MachineData{AppID: "app", UserID: "machine_1", Machine: event.Machine{MachineID: "machine_1", Kind: "agent", DisplayName: "Helper", Disabled: true}})
	if err != nil {
		t.Fatal(err)
	}
	want := `{"appId":"app","userId":"machine_1","machine":{"machineId":"machine_1","kind":"agent","displayName":"Helper","ownerUserId":"","organizationId":"","disabled":true}}`
	if string(body) != want {
		t.Errorf("body:\n%s\nwant\n%s", body, want)
	}
}

func TestAppDeleted(t *testing.T) {
	if got := event.Subject("", "app", event.AppDeleted); got != "ward.events.app.app.deleted" {
		t.Errorf("subject: %s", got)
	}
	m, err := event.Decode[event.AppData]("evt_1", []byte(`{"type":"app.deleted","timestamp":"2026-12-27T08:00:00Z","data":{"appId":"app"}}`))
	if err != nil || m.Type != event.AppDeleted || m.Data.AppID != "app" || m.Timestamp.IsZero() {
		t.Errorf("Decode: %+v, %v", m, err)
	}
}

// What is empty is not in the body, and neither is a phone number, ever.
func TestUserJSON(t *testing.T) {
	for want, u := range map[string]event.User{
		`{"userId":"u"}`: {UserID: "u"},
		`{"userId":"u","email":"a@b.test","emailVerified":true,"username":"ada","displayName":"Ada","picture":"ada.png","disabled":true,"disableReason":"spam","disableEndTime":"2026-12-20T08:00:00Z"}`: {
			DisableReason: "spam", DisableEndTime: time.Date(2026, 12, 20, 8, 0, 0, 0, time.UTC), UserID: "u", Email: "a@b.test", EmailVerified: true, Username: "ada", DisplayName: "Ada", Picture: "ada.png", Disabled: true,
		},
	} {
		body, err := json.Marshal(u)
		if err != nil || string(body) != want {
			t.Errorf("body:\n%s\nwant\n%s", body, want)
		}
		var got event.User
		if err := json.Unmarshal(body, &got); err != nil || got != u {
			t.Errorf("read back %+v, %v", got, err)
		}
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

func TestDecode(t *testing.T) {
	body := []byte(`{"type":"user.deleted","data":{"appId":"app","user":{"userId":"u"}}}`)
	if typ, err := event.TypeOf(body); err != nil || typ != event.UserDeleted {
		t.Errorf("TypeOf: %q, %v", typ, err)
	}
	if m, err := event.Decode[event.UserData]("evt_1", body); err != nil || m.ID != "evt_1" || m.Type != event.UserDeleted || m.Data.User.UserID != "u" {
		t.Errorf("Decode: %+v, %v", m, err)
	}
	for _, bad := range []string{`nope`, `{"type":5}`, `[]`} {
		if _, err := event.TypeOf([]byte(bad)); !errors.Is(err, event.ErrMalformed) {
			t.Errorf("TypeOf %s: %v", bad, err)
		}
	}
	if _, err := event.Decode[event.UserData]("e", []byte(`{"type":"user.deleted","data":[]}`)); !errors.Is(err, event.ErrMalformed) {
		t.Errorf("data of another type: %v", err)
	}
}
