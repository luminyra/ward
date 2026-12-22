package factor

import (
	"errors"
	"strings"
	"testing"
	"time"
	"uuid"

	"github.com/luminyra/ward/internal/domain/session"
)

// The vectors of RFC 6238, appendix B, for SHA-1, cut to six digits: an
// authenticator stored by any version of ward takes them.
func TestPasswords(t *testing.T) {
	for unix, want := range map[int64]string{
		59: "287082", 1111111109: "081804", 1111111111: "050471", 1234567890: "005924", 2000000000: "279037", 20000000000: "353130",
	} {
		at := time.Unix(unix, 0)
		totp := RestoreTOTP(uuid.NewV7(), []byte("12345678901234567890"), &at, 0, at)
		if err := totp.Verify(want, at); err != nil || totp.LastStep() != unix/30 {
			t.Errorf("at %d: %s: %v, step %d", unix, want, err, totp.LastStep())
		}
	}
}

// shown is what the authenticator shows at a time.
func shown(t *testing.T, totp *TOTP, at time.Time) string {
	t.Helper()
	code, err := passwords.Code(totp.Secret(), at)
	if err != nil {
		t.Fatal(err)
	}
	return code
}

func TestVerify(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	totp := NewTOTP(uuid.NewV7(), now)
	at := func(offset int64) string { return shown(t, totp, now.Add(time.Duration(offset)*30*time.Second)) }
	for _, offset := range []int64{-2, 2} {
		if err := totp.Verify(at(offset), now); !errors.Is(err, ErrInvalidCode) {
			t.Errorf("%d periods off: %v", offset, err)
		}
	}
	if totp.Confirmed() {
		t.Fatal("confirmed by a wrong password")
	}
	if err := totp.Verify(at(0), now); err != nil || !totp.Confirmed() || !totp.ConfirmedAt().Equal(now) {
		t.Fatalf("the current password: %v", err)
	}
	// Neither it nor an earlier one works again.
	for _, offset := range []int64{-1, 0} {
		if err := totp.Verify(at(offset), now); !errors.Is(err, ErrInvalidCode) {
			t.Errorf("replayed %d: %v", offset, err)
		}
	}
	if err := totp.Verify(at(1), now); err != nil || totp.LastStep() != now.Unix()/30+1 {
		t.Fatalf("the next password: %v", err)
	}

	restored := RestoreTOTP(totp.UserID(), totp.Secret(), totp.ConfirmedAt(), totp.LastStep(), totp.CreatedAt())
	if *restored.ConfirmedAt() != now || restored.LastStep() != totp.LastStep() {
		t.Fatalf("restored %+v", restored)
	}
	// A confirmed authenticator does not age.
	later := now.Add(EnrollmentLifetime)
	if err := restored.Verify(shown(t, restored, later), later); err != nil {
		t.Fatalf("a confirmed one, later: %v", err)
	}
	// An unconfirmed one does.
	abandoned := NewTOTP(uuid.NewV7(), now)
	if err := abandoned.Verify(shown(t, abandoned, later), later); !errors.Is(err, ErrNotEnrolled) || abandoned.Confirmed() {
		t.Fatalf("an old enrolment: %v", err)
	}
}

// The URIs that authenticator apps have been shown must not change by a byte.
func TestURI(t *testing.T) {
	totp := RestoreTOTP(uuid.NewV7(), []byte("12345678901234567890"), nil, 0, time.Time{})
	const secret = "&secret=GEZDGNBVGY3TQOJQGEZDGNBVGY3TQOJQ"
	for _, c := range []struct{ issuer, account, want string }{
		{"Ada's Shop", "ada@example.test", "otpauth://totp/Ada%27s%20Shop:ada@example.test?issuer=Ada%27s%20Shop" + secret},
		// A colon would end the issuer, and a + would not read as a space.
		{"My Shop: EU+", "ada", "otpauth://totp/My%20Shop%20EU+:ada?issuer=My%20Shop%20EU%2B" + secret},
		{"小店 / A&B?#%", "+8613800138000", "otpauth://totp/%E5%B0%8F%E5%BA%97%20/%20A&B%3F%23%25:+8613800138000?issuer=%E5%B0%8F%E5%BA%97%20%2F%20A%26B%3F%23%25" + secret},
		{"Shop\t\n:", "ada", "otpauth://totp/Shop:ada?issuer=Shop" + secret},
	} {
		if got, err := totp.URI(c.issuer, c.account); err != nil || got != c.want {
			t.Errorf("got  %s, %v\nwant %s", got, err, c.want)
		}
	}
}

func TestRecoveryCodes(t *testing.T) {
	codes, digests := NewRecoveryCodes()
	if len(codes) != 10 || len(digests) != 10 {
		t.Fatalf("%d codes, %d digests", len(codes), len(digests))
	}
	seen := map[string]bool{}
	for i, c := range codes {
		if len(c) != 19 || strings.Count(c, "-") != 3 || strings.ToLower(c) != c || seen[c] || !IsRecoveryCode(c) {
			t.Fatalf("code %q", c)
		}
		seen[c] = true
		typed := " " + strings.ToUpper(strings.Replace(c, "-", " ", 2))
		if RecoveryDigest(typed) != digests[i] {
			t.Errorf("%q typed as %q is another code", c, typed)
		}
	}
	if IsRecoveryCode("123456") {
		t.Error("six digits taken for a recovery code")
	}
}

func TestPending(t *testing.T) {
	now := time.Now()
	p := NewPending(uuid.NewV7(), uuid.NewV7(), uuid.NewV7(), "hash", session.Device{ID: "d", Platform: session.IOS}, now)
	if p.Check(now, "hash") != nil || !errors.Is(p.Check(now, "another"), ErrNoPending) {
		t.Fatal("the password is not told apart")
	}
	if err := p.Try(now, "another"); !errors.Is(err, ErrNoPending) || p.Tries() != 0 {
		t.Fatalf("another password: %v", err)
	}
	for range maxTries {
		if err := p.Try(now, "hash"); err != nil {
			t.Fatal(err)
		}
	}
	if err := p.Try(now, "hash"); !errors.Is(err, ErrNoPending) {
		t.Fatalf("a try too many: %v", err)
	}
	restored := RestorePending(p.ID(), p.AppID(), p.UserID(), p.Password(), p.Device(), 0, p.ExpiresAt())
	if err := restored.Try(now.Add(PendingLifetime), "hash"); !errors.Is(err, ErrNoPending) || restored.Tries() != 0 {
		t.Fatalf("an expired sign-in: %v", err)
	}
	if restored.Check(now, "hash") != nil || restored.Device() != p.Device() {
		t.Fatalf("restored %+v", restored)
	}
}
