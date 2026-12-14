package session

import (
	"errors"
	"slices"
	"testing"
	"time"
	"uuid"
)

// on starts a session of user on the device, last used at.
func on(user uuid.UUID, d Device, at time.Time) *Session {
	s, _ := Start(uuid.NewV7(), uuid.NewV7(), user, at, policy)
	s.SetDevice(d)
	return s
}

// ended returns what endings end, as "reason index" of each session in
// open.
func ended(open []*Session, endings []Ending) []string {
	var got []string
	for _, e := range endings {
		got = append(got, string(e.Reason)+" "+string(rune('0'+slices.Index(open, e.Session))))
	}
	return got
}

func TestAdmit(t *testing.T) {
	user := uuid.NewV7()
	phone := Device{ID: "phone", Platform: IOS}
	open := []*Session{
		on(user, Device{ID: "tablet", Platform: IOS}, t0.Add(3*time.Hour)), // 0
		on(user, Device{}, t0),                                             // 1, a browser
		on(user, phone, t0.Add(time.Hour)),                                 // 2
		on(user, Device{ID: "pc", Platform: Windows}, t0.Add(2*time.Hour)), // 3
	}
	for name, tc := range map[string]struct {
		policy LoginPolicy
		device Device
		want   []string
		err    error
	}{
		"allow by default": {LoginPolicy{}, Device{ID: "new", Platform: IOS}, nil, nil},
		"the same device":  {LoginPolicy{}, phone, []string{"replaced 2"}, nil},
		"replace the platform": {
			LoginPolicy{Rules: []PlatformRule{{IOS, Replace}}}, Device{ID: "new", Platform: IOS},
			[]string{"replaced 0", "replaced 2"}, nil,
		},
		"reject the platform": {
			LoginPolicy{Rules: []PlatformRule{{IOS, Reject}}}, Device{ID: "new", Platform: IOS}, nil, ErrSignInRejected,
		},
		"another platform's rule": {
			LoginPolicy{Rules: []PlatformRule{{Android, Reject}}}, Device{ID: "new", Platform: IOS}, nil, nil,
		},
		"no platform, no rule": {
			LoginPolicy{Rules: []PlatformRule{{IOS, Reject}, {Web, Reject}}}, Device{}, nil, nil,
		},
		"reject spares the same device": {
			LoginPolicy{Rules: []PlatformRule{{Windows, Reject}}}, Device{ID: "pc", Platform: Windows}, []string{"replaced 3"}, nil,
		},
		"limit ends the least recently used": {
			LoginPolicy{MaxSessions: 3}, Device{ID: "new", Platform: MacOS}, []string{"session_limit 1", "session_limit 2"}, nil,
		},
		"replaced ones make room": {
			LoginPolicy{Rules: []PlatformRule{{IOS, Replace}}, MaxSessions: 3}, Device{ID: "new", Platform: IOS},
			[]string{"replaced 0", "replaced 2"}, nil,
		},
		"limit of one": {
			LoginPolicy{MaxSessions: 1}, phone, []string{"replaced 2", "session_limit 1", "session_limit 3", "session_limit 0"}, nil,
		},
	} {
		got, err := tc.policy.Admit(slices.Clone(open), tc.device)
		if !errors.Is(err, tc.err) {
			t.Errorf("%s: got %v, want %v", name, err, tc.err)
			continue
		}
		if names := ended(open, got); !slices.Equal(names, tc.want) {
			t.Errorf("%s: ended %v, want %v", name, names, tc.want)
		}
	}
	if got, err := (LoginPolicy{MaxSessions: 1}).Admit(nil, phone); err != nil || len(got) != 0 {
		t.Fatalf("a first session: %v, %v", got, err)
	}
}

func TestLoginPolicyValidate(t *testing.T) {
	ok := LoginPolicy{Rules: []PlatformRule{{Windows, Reject}, {IOS, Replace}, {Web, Allow}}, MaxSessions: MaxSessionsLimit}
	if err := ok.Validate(); err != nil {
		t.Fatal(err)
	}
	if n := ok.Normalized(); !slices.Equal(n.Rules, []PlatformRule{{IOS, Replace}, {Windows, Reject}, {Web, Allow}}) || n.MaxSessions != MaxSessionsLimit {
		t.Fatalf("normalized %+v", n)
	}
	if ok.ConflictOf(Windows) != Reject || ok.ConflictOf(Android) != Allow || ok.ConflictOf("") != Allow {
		t.Fatal("ConflictOf misread the rules")
	}
	bad := LoginPolicy{Rules: []PlatformRule{{"", Allow}, {IOS, "kick"}, {IOS, Allow}}, MaxSessions: -1}
	want := []string{"platform_rules[0].platform", "platform_rules[1].conflict", "platform_rules[2].platform", "max_sessions"}
	if got := fields(bad.Validate()); !slices.Equal(got, want) {
		t.Fatalf("got %v", got)
	}
	if got := fields(LoginPolicy{MaxSessions: MaxSessionsLimit + 1}.Validate()); !slices.Equal(got, []string{"max_sessions"}) {
		t.Fatalf("got %v", got)
	}
}
