package devicelogin_test

import (
	"errors"
	"slices"
	"testing"
	"time"
	"uuid"

	"github.com/luminyra/veto"
	"github.com/luminyra/ward/internal/domain/activity"
	"github.com/luminyra/ward/internal/domain/devicelogin"
	"github.com/luminyra/ward/internal/domain/session"
)

var (
	now                 = time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC)
	shop, ada, browser  = uuid.NewV7(), uuid.NewV7(), uuid.NewV7()
	eve, other, another = uuid.NewV7(), uuid.NewV7(), uuid.NewV7()
)

func begin(t *testing.T, method devicelogin.Method) (l *devicelogin.Login, code, secret string) {
	t.Helper()
	l, code, secret, err := devicelogin.Begin(shop, method, session.Device{Platform: session.MacOS}, activity.Client{}, now, devicelogin.Lifetime)
	if err != nil {
		t.Fatal(err)
	}
	return l, code, secret
}

func claimed(t *testing.T, method devicelogin.Method) *devicelogin.Login {
	t.Helper()
	l, _, _ := begin(t, method)
	if err := l.Claim(shop, ada, now); err != nil || l.State != devicelogin.Claimed || l.UserID != ada {
		t.Fatalf("claim: %v, %+v", err, l)
	}
	return l
}

func invalid(t *testing.T, name string, err error) {
	t.Helper()
	if !errors.Is(err, devicelogin.ErrInvalid) {
		t.Errorf("%s: %v", name, err)
	}
}

func TestBegin(t *testing.T) {
	l, code, secret := begin(t, devicelogin.Scan)
	if code == secret || len(code) < 43 || len(secret) < 43 || l.Code == l.Secret {
		t.Fatal("the code tells of the secret, or is short")
	}
	if len(l.Numbers) != 3 || !slices.Contains(l.Numbers, l.Number) || len(slices.Compact(slices.Sorted(slices.Values(l.Numbers)))) != 3 ||
		slices.Min(l.Numbers) < 10 || slices.Max(l.Numbers) > 99 {
		t.Fatalf("numbers %v, %d", l.Numbers, l.Number)
	}
	if l, _, _ := begin(t, devicelogin.Browser); l.Number != 0 || l.Numbers != nil {
		t.Fatalf("a browser is asked for a number: %v", l.Numbers)
	}
	for _, bad := range []struct {
		method devicelogin.Method
		device session.Device
	}{{"", session.Device{}}, {"mail", session.Device{}}, {devicelogin.Scan, session.Device{Platform: "symbian"}}} {
		_, _, _, err := devicelogin.Begin(shop, bad.method, bad.device, activity.Client{}, now, devicelogin.Lifetime)
		if _, ok := errors.AsType[*veto.Error](err); !ok {
			t.Errorf("%+v: %v", bad, err)
		}
	}
}

func TestClaim(t *testing.T) {
	l := claimed(t, devicelogin.Scan)
	if err := l.Claim(shop, ada, now); err != nil || l.State != devicelogin.Claimed {
		t.Fatalf("again: %v", err)
	}
	invalid(t, "another user", l.Claim(shop, eve, now))
	fresh, _, _ := begin(t, devicelogin.Scan)
	invalid(t, "another app", fresh.Claim(other, ada, now))
	invalid(t, "expired", fresh.Claim(shop, ada, now.Add(devicelogin.Lifetime)))
	if !fresh.Cancel(shop, now) {
		t.Fatal("nothing to cancel")
	}
	invalid(t, "cancelled", fresh.Claim(shop, ada, now))
}

func TestScan(t *testing.T) {
	l := claimed(t, devicelogin.Scan)
	invalid(t, "not approved", l.Redeem(shop, "", now))
	_, err := l.Approve(shop, eve, browser, l.Number, now)
	invalid(t, "another user approves", err)
	_, err = l.Approve(other, ada, browser, l.Number, now)
	invalid(t, "another app approves", err)
	if completion, err := l.Approve(shop, ada, browser, l.Number, now); err != nil || completion != "" || l.State != devicelogin.Approved || l.SessionID != browser {
		t.Fatalf("approve: %v, %+v", err, l)
	}
	invalid(t, "another app", l.Redeem(other, "", now))
	invalid(t, "too late", l.Redeem(shop, "", now.Add(devicelogin.RedeemWithin)))
	if err := l.Redeem(shop, "", now); err != nil || l.State != devicelogin.SignedIn {
		t.Fatalf("redeem: %v", err)
	}
	invalid(t, "again", l.Redeem(shop, "", now))
	_, err = l.Approve(shop, ada, browser, l.Number, now)
	invalid(t, "approve once done", err)
	invalid(t, "refuse once done", l.Refuse(shop, ada, now))
	if l.Cancel(shop, now) {
		t.Error("cancelled once done")
	}
	// Who approved it hears of the outcome.
	if err := l.Claim(shop, ada, now); err != nil || l.State != devicelogin.SignedIn {
		t.Errorf("claim once done: %v", err)
	}
}

func TestAnotherNumberRefuses(t *testing.T) {
	l := claimed(t, devicelogin.Scan)
	wrong := l.Numbers[slices.IndexFunc(l.Numbers, func(n int) bool { return n != l.Number })]
	if _, err := l.Approve(shop, ada, browser, wrong, now); !errors.Is(err, devicelogin.ErrMismatch) || l.State != devicelogin.Refused {
		t.Fatalf("got %v, %s", err, l.State)
	}
	_, err := l.Approve(shop, ada, browser, l.Number, now)
	invalid(t, "a second guess", err)
	invalid(t, "redeem", l.Redeem(shop, "", now))
}

func TestBrowser(t *testing.T) {
	l := claimed(t, devicelogin.Browser)
	first, err := l.Approve(shop, ada, browser, 0, now)
	if err != nil || first == "" {
		t.Fatalf("approve: %v", err)
	}
	invalid(t, "no completion", l.Redeem(shop, "", now))
	invalid(t, "a wrong completion", l.Redeem(shop, first+"x", now))
	_, err = l.Approve(shop, ada, another, 0, now)
	invalid(t, "another session approves again", err)
	second, err := l.Approve(shop, ada, browser, 0, now)
	if err != nil || second == first {
		t.Fatalf("approve again: %v", err)
	}
	invalid(t, "an earlier completion", l.Redeem(shop, first, now))
	if err := l.Redeem(shop, second, now); err != nil {
		t.Fatal(err)
	}
}

func TestRefuse(t *testing.T) {
	fresh, _, _ := begin(t, devicelogin.Scan)
	invalid(t, "unclaimed", fresh.Refuse(shop, ada, now))
	l := claimed(t, devicelogin.Scan)
	invalid(t, "another user", l.Refuse(shop, eve, now))
	invalid(t, "another app", l.Refuse(other, ada, now))
	if _, err := l.Approve(shop, ada, browser, l.Number, now); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := l.Refuse(shop, ada, now); err != nil || l.State != devicelogin.Refused {
			t.Fatalf("refuse: %v", err)
		}
	}
	invalid(t, "redeem", l.Redeem(shop, "", now))
}
