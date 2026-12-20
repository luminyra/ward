package sessions_test

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"
	"uuid"

	"github.com/luminyra/seal"
	"github.com/luminyra/veto"
	"github.com/luminyra/ward/internal/application/sessions"
	"github.com/luminyra/ward/internal/domain/activity"
	"github.com/luminyra/ward/internal/domain/session"
	"github.com/luminyra/ward/internal/domain/user"
	"github.com/luminyra/ward/pkg/clock"
)

// claims records the access tokens issued.
type claims struct{ issued []sessions.AccessToken }

func (c *claims) Issue(_ context.Context, t sessions.AccessToken) (string, time.Time, error) {
	c.issued = append(c.issued, t)
	return "jwt", now.Add(15 * time.Minute), nil
}

// signIn signs ada in from the device and returns the session it started.
func (f *fixture) signIn(t *testing.T, d session.Device) (*session.Session, sessions.Tokens, error) {
	t.Helper()
	tokens, err := f.service.Login(t.Context(), sessions.Credentials{AppID: appID, Identifier: "ada@example.test", Password: "pw", Device: d})
	if err != nil {
		return nil, tokens, err
	}
	return f.sessions.byToken[seal.HashOpaqueToken(tokens.RefreshToken)], tokens, nil
}

func TestLoginOnADevice(t *testing.T) {
	f := setup(now)
	f.users.add("ada@example.test", "hashed:pw", user.Active)
	issued := &claims{}
	f.service.Issuer = issued
	phone := session.Device{ID: "d-1", Platform: session.IOS, Name: "Ada's iPhone", Model: "iPhone16,2", AppVersion: "1.0"}
	s, tokens, err := f.signIn(t, phone)
	if err != nil {
		t.Fatal(err)
	}
	if s.Device() != phone {
		t.Fatalf("the session runs on %+v", s.Device())
	}
	if got := issued.issued[0]; got.DeviceID != "d-1" || got.Platform != session.IOS || got.SessionID != s.ID() {
		t.Fatalf("the access token claims %+v", got)
	}
	// A refresh keeps the device in the claims.
	if _, err := f.service.Refresh(t.Context(), appID, tokens.RefreshToken); err != nil {
		t.Fatal(err)
	}
	if got := issued.issued[1]; got.DeviceID != "d-1" || got.Platform != session.IOS {
		t.Fatalf("the refreshed access token claims %+v", got)
	}
	// A browser tells nothing.
	if s, _, err := f.signIn(t, session.Device{}); err != nil || s.Device() != (session.Device{}) || issued.issued[2].DeviceID != "" {
		t.Fatalf("a browser: %v", err)
	}

	_, err = f.service.Login(t.Context(), sessions.Credentials{AppID: appID, Identifier: "ada@example.test", Password: "pw",
		Device: session.Device{ID: "two words", Platform: "palm"}})
	if invalid, ok := errors.AsType[*veto.Error](err); !ok || len(invalid.Violations) != 2 || invalid.Violations[0].Field != "device.device_id" ||
		invalid.Violations[1].Field != "device.platform" {
		t.Fatalf("an invalid device: %v", err)
	}
}

func TestLoginPolicy(t *testing.T) {
	f := setup(now)
	ada := f.users.add("ada@example.test", "hashed:pw", user.Active)
	phone := session.Device{ID: "phone", Platform: session.IOS}
	first, _, err := f.signIn(t, phone)
	if err != nil {
		t.Fatal(err)
	}
	// Signing in again on the device replaces its session, whatever the
	// policy.
	again, _, err := f.signIn(t, phone)
	if err != nil || first.EndReason() != session.Replaced || again.EndedAt() != nil {
		t.Fatalf("again: %v, first ended for %q", err, first.EndReason())
	}

	f.policy = session.LoginPolicy{Rules: []session.PlatformRule{{Platform: session.IOS, Conflict: session.Reject}}}
	f.history.kinds()
	if _, _, err := f.signIn(t, session.Device{ID: "tablet", Platform: session.IOS}); !errors.Is(err, session.ErrSignInRejected) {
		t.Fatalf("got %v, want ErrSignInRejected", err)
	}
	if again.EndedAt() != nil || !slices.Equal(f.history.kinds(), []activity.Kind{activity.SignInRejected}) {
		t.Fatal("the rejected sign-in ended a session or was not recorded")
	}
	if _, _, err := f.signIn(t, session.Device{ID: "pc", Platform: session.Windows}); err != nil {
		t.Fatalf("another platform: %v", err)
	}

	f.policy.Rules[0].Conflict = session.Replace
	tablet, _, err := f.signIn(t, session.Device{ID: "tablet", Platform: session.IOS})
	if err != nil || again.EndReason() != session.Replaced || tablet.EndedAt() != nil {
		t.Fatalf("replace: %v, the phone ended for %q", err, again.EndReason())
	}

	// Beyond the limit the least recently used session ends.
	f.policy = session.LoginPolicy{MaxSessions: 2}
	open, _ := f.sessions.OpenOfUser(t.Context(), ada.ID(), now)
	if len(open) != 2 {
		t.Fatalf("%d sessions open", len(open))
	}
	open[1].Seen(activity.Client{}, now.Add(time.Minute))
	if _, _, err := f.signIn(t, session.Device{}); err != nil || open[0].EndReason() != session.SessionLimit || open[1].EndedAt() != nil {
		t.Fatalf("limit: %v, ended for %q", err, open[0].EndReason())
	}

	// A failing store or app lookup fails the sign-in.
	f.sessions.broken = true
	if _, _, err := f.signIn(t, phone); err == nil || errors.Is(err, session.ErrSignInRejected) {
		t.Fatalf("a failing store: %v", err)
	}
	f.sessions.broken = false
	failing := f.serviceWith(policy, clock.Fixed(now))
	failing.Apps = apps{}
	if _, err := failing.Login(t.Context(), sessions.Credentials{AppID: uuid.NewV7(), Identifier: "ada@example.test", Password: "pw"}); err == nil {
		t.Fatal("an unknown app was signed in to")
	}
	f.policy = session.LoginPolicy{Rules: []session.PlatformRule{{Platform: session.IOS, Conflict: session.Reject}}}
	f.history.err = errors.New("database down")
	if _, _, err := f.signIn(t, session.Device{ID: "watch", Platform: session.IOS}); err == nil || errors.Is(err, session.ErrSignInRejected) {
		t.Fatalf("a rejection that could not be recorded: %v", err)
	}
}

func TestEndReasons(t *testing.T) {
	f := setup(now)
	ada := f.users.add("ada@example.test", "hashed:pw", user.Active)
	later := f.serviceWith(policy, clock.Fixed(now.Add(time.Hour)))

	out, tokens, _ := f.signIn(t, session.Device{})
	if err := f.service.Logout(t.Context(), appID, tokens.RefreshToken); err != nil || out.EndReason() != session.Logout {
		t.Fatalf("logout: %v, %q", err, out.EndReason())
	}
	reused, tokens, _ := f.signIn(t, session.Device{})
	if _, err := later.Refresh(t.Context(), appID, tokens.RefreshToken); err != nil {
		t.Fatal(err)
	}
	if _, err := later.Refresh(t.Context(), appID, tokens.RefreshToken); !errors.Is(err, session.ErrInvalidToken) || reused.EndReason() != session.TokenReused {
		t.Fatalf("reuse: %v, %q", err, reused.EndReason())
	}
	revoked, _, _ := f.signIn(t, session.Device{})
	who := session.Identity{AppID: appID, UserID: ada.ID()}
	if err := f.service.Revoke(t.Context(), who, revoked.ID()); err != nil || revoked.EndReason() != session.Revoked {
		t.Fatalf("revoke: %v, %q", err, revoked.EndReason())
	}
	all, _, _ := f.signIn(t, session.Device{})
	if err := f.service.RevokeAll(t.Context(), who); err != nil || all.EndReason() != session.Revoked {
		t.Fatalf("revoke all: %v, %q", err, all.EndReason())
	}

	disabled, tokens, _ := f.signIn(t, session.Device{})
	f.users[ada.ID()] = user.Restore(ada.ID(), appID, ada.Claims(), "", "hashed:pw", user.Disabled, now)
	if _, err := later.Refresh(t.Context(), appID, tokens.RefreshToken); !errors.Is(err, session.ErrInvalidToken) || disabled.EndReason() != session.UserDisabled {
		t.Fatalf("disabled: %v, %q", err, disabled.EndReason())
	}
	f.users[ada.ID()] = ada
	deleted, tokens, _ := f.signIn(t, session.Device{})
	delete(f.users, ada.ID())
	if _, err := later.Refresh(t.Context(), appID, tokens.RefreshToken); !errors.Is(err, session.ErrInvalidToken) || deleted.EndReason() != session.UserDeleted {
		t.Fatalf("deleted: %v, %q", err, deleted.EndReason())
	}
}

func TestPush(t *testing.T) {
	f := setup(now)
	ada := f.users.add("ada@example.test", "hashed:pw", user.Active)
	phone, _, _ := f.signIn(t, session.Device{ID: "phone", Platform: session.IOS})
	laptop, _, _ := f.signIn(t, session.Device{})
	who := session.Identity{AppID: appID, UserID: ada.ID(), SessionID: phone.ID()}
	apns := session.PushTarget{Provider: session.APNs, Token: "abc", Environment: session.Sandbox}
	voip := session.PushTarget{Provider: session.APNsVoIP, Token: "voip", Environment: session.Sandbox}
	set := func(who session.Identity, p session.PushTarget) {
		t.Helper()
		if err := f.service.SetPush(t.Context(), who, p); err != nil {
			t.Fatal(err)
		}
	}
	// held lists what the backend reads, as session/provider=token.
	held := func() []string {
		t.Helper()
		targets, err := f.service.PushTargets(t.Context(), appID, ada.ID())
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, target := range targets {
			name := "phone"
			if target.Session == laptop {
				name = "laptop"
			}
			got = append(got, name+"/"+string(target.Provider)+"="+target.Token)
		}
		return got
	}
	expect := func(want ...string) {
		t.Helper()
		if got := held(); !slices.Equal(got, want) {
			t.Fatalf("got %v, want %v", got, want)
		}
	}

	// A session holds one token of each provider.
	set(who, apns)
	set(who, voip)
	expect("phone/apns=abc", "phone/apns_voip=voip")
	if own, err := f.service.PushRegistrations(t.Context(), who); err != nil || len(own) != 2 || !own[0].SetAt.Equal(now) {
		t.Fatalf("own: %v, %v", own, err)
	}
	// A token moves with the device to another session.
	set(session.Identity{AppID: appID, UserID: ada.ID(), SessionID: laptop.ID()}, apns)
	expect("phone/apns_voip=voip", "laptop/apns=abc")
	if err := f.service.UnregisterPush(t.Context(), appID, session.APNs, "abc"); err != nil {
		t.Fatal(err)
	}
	expect("phone/apns_voip=voip")

	// An empty token clears its provider's, and without one, all of them.
	set(who, apns)
	set(who, session.PushTarget{Provider: session.APNsVoIP})
	expect("phone/apns=abc")
	set(who, voip)
	set(who, session.PushTarget{})
	expect()

	if err := f.service.SetPush(t.Context(), who, session.PushTarget{Provider: session.APNs, Token: "abc"}); !slices.Equal(fieldsOf(err), []string{"environment"}) {
		t.Fatalf("no environment: %v", err)
	}
	if err := f.service.SetPush(t.Context(), who, session.PushTarget{Provider: "huawei"}); !slices.Equal(fieldsOf(err), []string{"provider"}) {
		t.Fatalf("clearing an unknown provider: %v", err)
	}
	if err := f.service.UnregisterPush(t.Context(), appID, "huawei", ""); !slices.Equal(fieldsOf(err), []string{"provider", "token"}) {
		t.Fatalf("unregister nothing: %v", err)
	}
	for name, claimed := range map[string]session.Identity{
		"no such session": {AppID: appID, UserID: ada.ID(), SessionID: uuid.NewV7()},
		"another user's":  {AppID: appID, UserID: uuid.NewV7(), SessionID: phone.ID()},
	} {
		if err := f.service.SetPush(t.Context(), claimed, apns); !errors.Is(err, session.ErrInvalidAccessToken) {
			t.Errorf("%s: got %v", name, err)
		}
	}
	if _, err := f.service.PushTargets(t.Context(), otherID, ada.ID()); !errors.Is(err, user.ErrNotFound) {
		t.Fatalf("another app's user: %v", err)
	}
	if _, err := f.service.PushTargets(t.Context(), appID, uuid.NewV7()); !errors.Is(err, user.ErrNotFound) {
		t.Fatalf("an unknown user: %v", err)
	}
	f.sessions.broken = true
	if err := f.service.SetPush(t.Context(), who, apns); err == nil {
		t.Fatal("a failing store was hidden")
	}
}

// fieldsOf returns the fields of a validation error.
func fieldsOf(err error) []string {
	invalid, ok := errors.AsType[*veto.Error](err)
	if !ok {
		return nil
	}
	var names []string
	for _, v := range invalid.Violations {
		names = append(names, v.Field)
	}
	return names
}
