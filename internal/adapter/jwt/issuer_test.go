package jwt

import (
	"encoding/base64"
	"errors"
	"strconv"
	"strings"
	"testing"
	"time"
	"uuid"

	"github.com/luminyra/seal"
	"github.com/luminyra/ward/internal/application/sessions"
	"github.com/luminyra/ward/internal/domain/session"
	"github.com/luminyra/ward/pkg/clock"
)

// keysOf makes Keys whose access tokens ring signs.
func keysOf(t *testing.T, ring *seal.KeyRing) Keys {
	t.Helper()
	key, err := seal.GenerateKey("ES256")
	if err != nil {
		t.Fatal(err)
	}
	ids, err := seal.NewKeyRing(key)
	if err != nil {
		t.Fatal(err)
	}
	return Keys{Access: ring, ID: ids}
}

func TestIssuer(t *testing.T) {
	key, err := seal.GenerateKey("EdDSA")
	if err != nil {
		t.Fatal(err)
	}
	ring, err := seal.NewKeyRing(key)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	issuer, err := NewIssuer("https://auth.example.test", keysOf(t, ring), 15*time.Minute, clock.Fixed(now))
	if err != nil {
		t.Fatal(err)
	}
	claims := sessions.AccessToken{
		AppID: uuid.NewV7(), UserID: uuid.NewV7(), SessionID: uuid.NewV7(), Email: "ada@example.test", EmailVerified: true,
		DeviceID: "d-1", Platform: session.IOS,
	}
	signed, expiresAt, err := issuer.Issue(t.Context(), claims)
	if err != nil {
		t.Fatal(err)
	}
	if !expiresAt.Equal(now.Truncate(time.Second).Add(15 * time.Minute)) {
		t.Fatalf("expires at %v", expiresAt)
	}
	verifier, err := seal.NewVerifier(seal.VerifierConfig{
		Issuer: "https://auth.example.test", Audience: []string{claims.AppID.String()}, Keys: ring,
		Now: func() time.Time { return now },
	})
	if err != nil {
		t.Fatal(err)
	}
	got, err := verifier.Verify(t.Context(), signed)
	if err != nil {
		t.Fatal(err)
	}
	if got.Subject != claims.UserID.String() || !got.ExpiresAt.Equal(expiresAt) ||
		!strings.Contains(string(got.Raw["sid"]), claims.SessionID.String()) || string(got.Raw["email_verified"]) != "true" ||
		string(got.Raw["device_id"]) != `"d-1"` || string(got.Raw["platform"]) != `"ios"` {
		t.Fatalf("got %+v", got)
	}
	// A session whose client told nothing of its device has no such claims.
	claims.DeviceID, claims.Platform = "", ""
	bare, _, err := issuer.Issue(t.Context(), claims)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := verifier.Verify(t.Context(), bare); err != nil || got.Raw["device_id"] != nil || got.Raw["platform"] != nil {
		t.Fatalf("got %+v, %v", got, err)
	}
	if _, err := NewIssuer("", keysOf(t, ring), time.Minute, clock.Fixed(now)); err == nil {
		t.Fatal("an empty issuer was accepted")
	}
}

func TestVerifier(t *testing.T) {
	key, err := seal.GenerateKey("EdDSA")
	if err != nil {
		t.Fatal(err)
	}
	ring, err := seal.NewKeyRing(key)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	const name = "https://auth.example.test"
	issuer, err := NewIssuer(name, keysOf(t, ring), 15*time.Minute, clock.Fixed(now))
	if err != nil {
		t.Fatal(err)
	}
	claims := sessions.AccessToken{AppID: uuid.NewV7(), UserID: uuid.NewV7(), SessionID: uuid.NewV7()}
	signed, _, err := issuer.Issue(t.Context(), claims)
	if err != nil {
		t.Fatal(err)
	}
	verifier := NewVerifier(name, keysOf(t, ring), clock.Fixed(now))
	got, err := verifier.Verify(t.Context(), signed)
	want := session.Identity{AppID: claims.AppID, UserID: claims.UserID, SessionID: claims.SessionID}
	if err != nil || got != want {
		t.Fatalf("got %+v, %v", got, err)
	}
	// The organization comes from the same verification, with the
	// audience's verifier reused.
	inOrg := claims
	inOrg.OrgID = uuid.NewV7()
	orgSigned, _, err := issuer.Issue(t.Context(), inOrg)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := verifier.Verify(t.Context(), orgSigned); err != nil || got.OrgID != inOrg.OrgID || got.SessionID != claims.SessionID {
		t.Fatalf("in an organization: %+v, %v", got, err)
	}

	parts := strings.Split(signed, ".")
	encode := base64.RawURLEncoding.EncodeToString
	other, _ := seal.GenerateKey("EdDSA")
	foreignRing, err := seal.NewKeyRing(other)
	if err != nil {
		t.Fatal(err)
	}
	foreign, _ := NewIssuer(name, keysOf(t, foreignRing), 15*time.Minute, clock.Fixed(now))
	forged, _, _ := foreign.Issue(t.Context(), claims)
	for label, token := range map[string]string{
		"not a JWT":          "a.b",
		"not base64":         "a.!!.c",
		"not JSON":           "a." + encode([]byte("x")) + ".c",
		"no audience":        "a." + encode([]byte("{}")) + ".c",
		"two audiences":      "a." + encode([]byte(`{"aud":["a","b"]}`)) + ".c",
		"another audience":   parts[0] + "." + encode([]byte(`{"aud":"`+uuid.NewV7().String()+`"}`)) + "." + parts[2],
		"another key":        forged,
		"an altered payload": parts[0] + "." + encode([]byte(`{"aud":["`+claims.AppID.String()+`"]}`)) + "." + parts[2],
	} {
		if _, err := verifier.Verify(t.Context(), token); !errors.Is(err, session.ErrInvalidAccessToken) {
			t.Errorf("%s: got %v, want ErrInvalidAccessToken", label, err)
		}
	}
	// Tokens that failed to verify leave no verifier behind.
	cached := 0
	verifier.access.Range(func(any, any) bool { cached++; return true })
	if cached != 1 {
		t.Errorf("%d cached verifiers, want 1", cached)
	}
	if _, err := NewVerifier("https://elsewhere.test", keysOf(t, ring), clock.Fixed(now)).Verify(t.Context(), signed); !errors.Is(err, session.ErrInvalidAccessToken) {
		t.Errorf("another issuer: %v", err)
	}
	if _, err := NewVerifier(name, keysOf(t, ring), clock.Fixed(now.Add(time.Hour))).Verify(t.Context(), signed); !errors.Is(err, session.ErrInvalidAccessToken) {
		t.Errorf("expired: %v", err)
	}
}

// An ID token is for the app to read: ward takes it back only to hear whom to
// sign out.
func TestIDToken(t *testing.T) {
	key, err := seal.GenerateKey("EdDSA")
	if err != nil {
		t.Fatal(err)
	}
	ring, err := seal.NewKeyRing(key)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Truncate(time.Second)
	const name = "https://auth.example.test"
	keys := keysOf(t, ring)
	issuer, err := NewIssuer(name, keys, 15*time.Minute, clock.Fixed(now))
	if err != nil {
		t.Fatal(err)
	}
	claims := sessions.IDToken{
		AppID: uuid.NewV7(), UserID: uuid.NewV7(), SessionID: uuid.NewV7(), Nonce: "n", AuthTime: now.Add(-time.Hour),
		Email: "ada@example.test", Username: "ada", DisplayName: "Ada", Phone: "+8613800138000", PhoneVerified: true,
		Picture: "https://cdn.example.test/ada.png",
	}
	signed, err := issuer.IssueID(t.Context(), claims)
	if err != nil {
		t.Fatal(err)
	}
	reader, err := seal.NewVerifier(seal.VerifierConfig{
		Issuer: name, Audience: []string{claims.AppID.String()}, Keys: keys.ID, Now: func() time.Time { return now },
	})
	if err != nil {
		t.Fatal(err)
	}
	got, err := reader.Verify(t.Context(), signed)
	if err != nil || got.Subject != claims.UserID.String() {
		t.Fatalf("got %+v, %v", got, err)
	}
	for claim, want := range map[string]string{
		"nonce": `"n"`, "preferred_username": `"ada"`, "name": `"Ada"`, "picture": `"https://cdn.example.test/ada.png"`, "email": `"ada@example.test"`, "email_verified": "false",
		"phone_number": `"+8613800138000"`, "phone_number_verified": "true", "sid": `"` + claims.SessionID.String() + `"`,
		"auth_time": strconv.FormatInt(claims.AuthTime.Unix(), 10),
	} {
		if string(got.Raw[claim]) != want {
			t.Errorf("%s: %s, want %s", claim, got.Raw[claim], want)
		}
	}

	// A verifier of access tokens that checks no type takes no ID token, its
	// keys being others.
	ofAPI, err := seal.NewVerifier(seal.VerifierConfig{
		Issuer: name, Audience: []string{claims.AppID.String()}, Keys: ring, Now: func() time.Time { return now },
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ofAPI.Verify(t.Context(), signed); !errors.Is(err, seal.ErrUnauthenticated) {
		t.Errorf("an ID token by the access keys: %v", err)
	}

	verifier := NewVerifier(name, keys, clock.Fixed(now))
	if _, err := verifier.Verify(t.Context(), signed); !errors.Is(err, session.ErrInvalidAccessToken) {
		t.Errorf("an ID token as access token: %v", err)
	}
	later := NewVerifier(name, keys, clock.Fixed(now.Add(time.Hour)))
	if who, err := verifier.LogoutHint(t.Context(), signed); err != nil || who.SessionID != claims.SessionID {
		t.Fatal(who, err)
	}
	if who, err := later.LogoutHint(t.Context(), signed); err != nil || who != (session.Identity{AppID: claims.AppID}) {
		t.Fatal(who, err)
	}
	parts := strings.Split(signed, ".")
	sig, _ := base64.RawURLEncoding.DecodeString(parts[2])
	sig[0] ^= 1
	parts[2] = base64.RawURLEncoding.EncodeToString(sig)
	if _, err := later.LogoutHint(t.Context(), strings.Join(parts, ".")); !errors.Is(err, session.ErrInvalidAccessToken) {
		t.Fatal(err)
	}
	who, err := later.Hint(t.Context(), signed, 2*time.Hour)
	if err != nil || who != (session.Identity{AppID: claims.AppID, UserID: claims.UserID, SessionID: claims.SessionID}) {
		t.Errorf("an expired hint: %+v %v", who, err)
	}
	access, _, err := issuer.Issue(t.Context(), sessions.AccessToken{AppID: claims.AppID, UserID: claims.UserID, SessionID: claims.SessionID})
	if err != nil {
		t.Fatal(err)
	}
	for label, refused := range map[string]func() error{
		"an access token": func() error { _, err := later.Hint(t.Context(), access, time.Hour); return err },
		"too old":         func() error { _, err := later.Hint(t.Context(), signed, time.Minute); return err },
		"not a JWT":       func() error { _, err := later.Hint(t.Context(), "x", time.Hour); return err },
		"another issuer": func() error {
			_, err := NewVerifier("https://elsewhere.test", keys, clock.Fixed(now)).Hint(t.Context(), signed, time.Hour)
			return err
		},
	} {
		if err := refused(); !errors.Is(err, session.ErrInvalidAccessToken) {
			t.Errorf("%s: %v", label, err)
		}
	}
}
