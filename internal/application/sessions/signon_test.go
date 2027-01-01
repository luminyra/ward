package sessions_test

import (
	"context"
	"crypto/sha256"
	"errors"
	"slices"
	"testing"
	"time"
	"uuid"

	"github.com/luminyra/seal"
	"github.com/luminyra/ward/internal/application/sessions"
	"github.com/luminyra/ward/internal/domain/activity"
	"github.com/luminyra/ward/internal/domain/app"
	"github.com/luminyra/ward/internal/domain/oauth"
	"github.com/luminyra/ward/internal/domain/session"
	"github.com/luminyra/ward/internal/domain/user"
	"github.com/luminyra/ward/pkg/clock"
)

// authCodes keeps authorization codes.
type authCodes map[[sha256.Size]byte]*oauth.Code

func (m authCodes) Add(_ context.Context, c *oauth.Code) error {
	m[c.Digest] = c
	return nil
}

func (m authCodes) Redeem(_ context.Context, digest [sha256.Size]byte, fn func(*oauth.Code) error) error {
	found, ok := m[digest]
	if !ok {
		return oauth.ErrInvalidGrant
	}
	kept := *found
	if err := fn(&kept); err != nil {
		return err
	}
	*found = kept
	return nil
}

func (m authCodes) SessionOf(_ context.Context, digest [sha256.Size]byte) (uuid.UUID, error) {
	found, ok := m[digest]
	if !ok {
		return uuid.UUID{}, oauth.ErrInvalidGrant
	}
	return found.SessionID, nil
}

// idIssuer keeps the last ID token it was asked to sign.
type idIssuer struct{ last sessions.IDToken }

func (i *idIssuer) IssueID(_ context.Context, t sessions.IDToken) (string, error) {
	i.last = t
	return "id-token", nil
}

// The verifier and challenge of RFC 7636, appendix B.
const (
	codeVerifier  = "dBjftJeZ4CVP-mB92K27uhbUJU1p1r_wW1gFWFOEjXk"
	codeChallenge = "E9Melhoa2OwvFrEMTJguCHaoeK1t8URWbuGJSstw-cM"
	callback      = "https://shop.test/callback"
)

type signingOn struct {
	*fixture
	ids     *idIssuer
	service *sessions.Service
	ada     *user.User
}

func signOnSetup(t *testing.T) signingOn {
	t.Helper()
	f := setup(now)
	s := signingOn{fixture: f, ids: &idIssuer{}, service: f.service, ada: f.users.add("ada@example.test", "hashed:pw", user.Active)}
	f.service.IDs, f.service.AuthCodes = s.ids, authCodes{}
	return s
}

// signOn signs ada in at the login page.
func (s signingOn) signOn(t *testing.T) (*session.Session, string) {
	t.Helper()
	tokens, err := s.service.Login(sessions.ForSignOn(t.Context()), adaSignsIn)
	if err != nil {
		t.Fatal(err)
	}
	if tokens.AccessToken != "" || tokens.RefreshToken == "" {
		t.Fatalf("got %+v", tokens)
	}
	found, err := s.service.SignOn(t.Context(), shopApp(t), tokens.RefreshToken)
	if err != nil {
		t.Fatal(err)
	}
	return found, tokens.RefreshToken
}

// startedBy returns the ID of the session of a refresh token.
func startedBy(s signingOn, refreshToken string) uuid.UUID {
	return s.sessions.byToken[seal.HashOpaqueToken(refreshToken)].ID()
}

// shopApp is the app the login page signs in to.
func shopApp(t *testing.T) *app.App {
	t.Helper()
	found, err := apps{}.Get(t.Context(), appID)
	if err != nil {
		t.Fatal(err)
	}
	return found
}

// code grants the app a code for the sign-on.
func (s signingOn) code(t *testing.T, signOn *session.Session, appID uuid.UUID, scopes ...string) sessions.CodeExchange {
	t.Helper()
	code, err := s.service.Authorize(t.Context(), signOn, sessions.Authorization{
		AppID: appID, RedirectURI: callback, Challenge: codeChallenge, Nonce: "n", Scopes: scopes,
	})
	if err != nil {
		t.Fatal(err)
	}
	return sessions.CodeExchange{AppID: appID, Code: code, RedirectURI: callback, Verifier: codeVerifier}
}

func TestSignOn(t *testing.T) {
	s := signOnSetup(t)
	signOn, token := s.signOn(t)
	if !signOn.IsSignOn() || s.history.kinds() != nil {
		t.Fatal("a sign-on is no sign-in to an app")
	}
	if _, err := s.service.Refresh(t.Context(), appID, token); !errors.Is(err, session.ErrInvalidToken) || !signOn.Open(now) {
		t.Fatalf("refreshing a sign-on: %v", err)
	}
	for name, of := range map[string]string{"no token": "", "an unknown token": "x"} {
		if _, err := s.service.SignOn(t.Context(), shopApp(t), of); !errors.Is(err, session.ErrInvalidToken) {
			t.Errorf("%s: %v", name, err)
		}
	}
	other, err := apps{}.Get(t.Context(), otherID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.service.SignOn(t.Context(), other, token); !errors.Is(err, session.ErrInvalidToken) {
		t.Errorf("an app of another pool: %v", err)
	}

	// An app of the pool gets a session of its own.
	s.ada.SetPicture("https://cdn.example.test/ada.png")
	granted, err := s.service.Exchange(t.Context(), s.code(t, signOn, sharedID, oauth.ScopeOpenID, oauth.ScopeEmail))
	if err != nil {
		t.Fatal(err)
	}
	if granted.AccessToken == "" || granted.RefreshToken == "" || granted.IDToken != "id-token" ||
		!slices.Equal(s.history.kinds(), []activity.Kind{activity.SignedIn}) {
		t.Fatalf("got %+v", granted)
	}
	if s.ids.last.AppID != sharedID || s.ids.last.UserID != s.ada.ID() || s.ids.last.Nonce != "n" || s.ids.last.Email != "ada@example.test" ||
		s.ids.last.Username != "" || s.ids.last.Picture != "" || !s.ids.last.AuthTime.Equal(signOn.CreatedAt()) {
		t.Fatalf("ID token %+v", s.ids.last)
	}
	// The picture comes with the profile, and only as a URL.
	for picture, want := range map[user.Picture]string{"https://cdn.example.test/ada.png": "https://cdn.example.test/ada.png", "ada.png": ""} {
		s.ada.SetPicture(picture)
		_, err := s.service.Exchange(t.Context(), s.code(t, signOn, sharedID, oauth.ScopeOpenID, oauth.ScopeProfile))
		if err != nil || s.ids.last.Picture != want {
			t.Fatalf("%s: %q, %v", picture, s.ids.last.Picture, err)
		}
	}
	// Without openid there is no ID token.
	plain, err := s.service.Exchange(t.Context(), s.code(t, signOn, appID))
	if err != nil || plain.IDToken != "" {
		t.Fatalf("got %+v, %v", plain, err)
	}
	// The access token says whose userinfo to give.
	s.service.Verifier = verifier{session.Identity{AppID: appID, UserID: s.ada.ID(), SessionID: startedBy(s, plain.RefreshToken)}}
	if u, of, err := s.service.UserOf(t.Context(), "good", nil); err != nil || u.ID() != s.ada.ID() || of != appID {
		t.Errorf("UserOf: %v %v %v", u, of, err)
	}
	if _, _, err := s.service.UserOf(t.Context(), "nonsense", nil); !errors.Is(err, session.ErrInvalidAccessToken) {
		t.Errorf("a token that is none: %v", err)
	}

	// Signing out ends what the sign-on started, and only once.
	for range 2 {
		if err := s.service.SignOut(t.Context(), shopApp(t), token); err != nil {
			t.Fatal(err)
		}
	}
	if open, _ := s.sessions.OpenOfUser(t.Context(), s.ada.ID(), now); len(open) != 0 {
		t.Fatalf("open %v", open)
	}
	s.history.kinds()
}

func TestExchangeRefuses(t *testing.T) {
	s := signOnSetup(t)
	signOn, token := s.signOn(t)
	ctx := t.Context()

	wrong := s.code(t, signOn, appID)
	wrong.Verifier = codeVerifier + "x"
	if _, err := s.service.Exchange(ctx, wrong); !errors.Is(err, oauth.ErrInvalidGrant) {
		t.Errorf("another verifier: %v", err)
	}

	// A code traded twice ends what it was traded for.
	twice := s.code(t, signOn, appID)
	granted, err := s.service.Exchange(ctx, twice)
	if err != nil {
		t.Fatal(err)
	}
	s.history.kinds()
	if _, err := s.service.Exchange(ctx, twice); !errors.Is(err, oauth.ErrInvalidGrant) {
		t.Errorf("again: %v", err)
	}
	if _, err := s.service.Refresh(ctx, appID, granted.RefreshToken); !errors.Is(err, session.ErrInvalidToken) {
		t.Errorf("after a reuse: %v", err)
	}
	if got := s.history.kinds(); !slices.Equal(got, []activity.Kind{activity.TokenReused}) {
		t.Errorf("recorded %v", got)
	}

	// The app's login policy applies to what starts from a sign-on, and does
	// not count the sign-on.
	s.policy = session.LoginPolicy{MaxSessions: 1}
	for range 2 {
		if _, err := s.service.Exchange(ctx, s.code(t, signOn, appID)); err != nil {
			t.Fatal(err)
		}
	}
	if open, _ := s.sessions.OpenOfUser(ctx, s.ada.ID(), now); len(open) != 2 || !signOn.Open(now) {
		t.Errorf("open %d", len(open))
	}
	s.policy = session.LoginPolicy{}

	late := s.code(t, signOn, appID)
	s.service.Clock = clock.Fixed(now.Add(oauth.CodeLifetime))
	if _, err := s.service.Exchange(ctx, late); !errors.Is(err, oauth.ErrInvalidGrant) {
		t.Errorf("too late: %v", err)
	}
	s.service.Clock = clock.Fixed(now)

	// A sign-on that ended grants nothing more.
	before := s.code(t, signOn, appID)
	if err := s.service.SignOut(ctx, shopApp(t), token); err != nil {
		t.Fatal(err)
	}
	if _, err := s.service.Exchange(ctx, before); !errors.Is(err, oauth.ErrInvalidGrant) {
		t.Errorf("after signing out: %v", err)
	}
}

// Revoking a sign-on signs the browser out of what it signed in to.
func TestRevokeSignOn(t *testing.T) {
	s := signOnSetup(t)
	signOn, _ := s.signOn(t)
	granted, err := s.service.Exchange(t.Context(), s.code(t, signOn, sharedID))
	if err != nil {
		t.Fatal(err)
	}
	if err := s.service.Revoke(t.Context(), session.Identity{UserID: s.ada.ID()}, signOn.ID()); err != nil {
		t.Fatal(err)
	}
	if _, err := s.service.Refresh(t.Context(), sharedID, granted.RefreshToken); !errors.Is(err, session.ErrInvalidToken) {
		t.Errorf("the app's session: %v", err)
	}
}

// A sign-on lasts as long as it is visited, and a disabled account has none.
func TestSignOnEnds(t *testing.T) {
	s := signOnSetup(t)
	_, token := s.signOn(t)
	s.service.Clock = clock.Fixed(now.Add(policy.Idle + time.Second))
	if _, err := s.service.SignOn(t.Context(), shopApp(t), token); !errors.Is(err, session.ErrInvalidToken) {
		t.Errorf("idle: %v", err)
	}
	s.service.Clock = clock.Fixed(now)
	_, token = s.signOn(t)
	s.ada.Disable(user.Disabling{})
	if _, err := s.service.SignOn(t.Context(), shopApp(t), token); !errors.Is(err, session.ErrInvalidToken) {
		t.Errorf("disabled: %v", err)
	}
}

// Signing in again in a browser leaves nothing that it cannot sign out: the
// same user's earlier sessions move to the new sign-on, and another user's
// end.
func TestReplaceSignOn(t *testing.T) {
	s := signOnSetup(t)
	ctx := t.Context()
	first, firstToken := s.signOn(t)
	granted, err := s.service.Exchange(ctx, s.code(t, first, appID))
	if err != nil {
		t.Fatal(err)
	}
	second, secondToken := s.signOn(t)
	replaced, err := s.service.ReplaceSignOn(ctx, shopApp(t), firstToken, secondToken)
	if err != nil || replaced.ID() != second.ID() || first.Open(now) {
		t.Fatalf("got %v, %v", replaced, err)
	}
	for _, previous := range []string{"", "unknown", secondToken, granted.RefreshToken} {
		if got, err := s.service.ReplaceSignOn(ctx, shopApp(t), previous, secondToken); err != nil || got.ID() != second.ID() {
			t.Fatalf("previous %q: %v", previous, err)
		}
	}
	if _, err := s.service.Refresh(ctx, appID, granted.RefreshToken); err != nil {
		t.Fatalf("the earlier session: %v", err)
	}

	s.users.add("bob@example.test", "hashed:pw", user.Active)
	bobs, err := s.service.Login(sessions.ForSignOn(ctx), sessions.Credentials{AppID: appID, Identifier: "bob@example.test", Password: "pw"})
	if err != nil {
		t.Fatal(err)
	}
	s.history.kinds()
	if _, err := s.service.ReplaceSignOn(ctx, shopApp(t), secondToken, bobs.RefreshToken); err != nil {
		t.Fatal(err)
	}
	if open, _ := s.sessions.OpenOfUser(ctx, s.ada.ID(), now); len(open) != 0 {
		t.Fatalf("ada's sessions stay: %d", len(open))
	}
	if got := s.history.kinds(); !slices.Equal(got, []activity.Kind{activity.SignedOut}) {
		t.Errorf("recorded %v", got)
	}
}

// What a sign-on started is signed out with it even once it has lapsed, by
// the browser's cookie or by the session an ID token names.
func TestSignOutAfterTheSignOnLapsed(t *testing.T) {
	for name, signOut := range map[string]func(s signingOn, token string, started uuid.UUID) error{
		"by the cookie": func(s signingOn, token string, _ uuid.UUID) error {
			return s.service.SignOut(context.Background(), shopApp(t), token)
		},
		"by the ID token": func(s signingOn, _ string, started uuid.UUID) error {
			return s.service.SignOutOf(context.Background(), s.ada.ID(), started)
		},
	} {
		s := signOnSetup(t)
		signOn, token := s.signOn(t)
		granted, err := s.service.Exchange(t.Context(), s.code(t, signOn, appID))
		if err != nil {
			t.Fatal(err)
		}
		started := startedBy(s, granted.RefreshToken)
		signOn.End(now, session.PasswordChanged)
		if err := signOut(s, token, started); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if open, _ := s.sessions.OpenOfUser(t.Context(), s.ada.ID(), now); len(open) != 0 {
			t.Errorf("%s: %d sessions stay", name, len(open))
		}
	}
	s := signOnSetup(t)
	signOn, _ := s.signOn(t)
	for name, of := range map[string][2]uuid.UUID{
		"no such session": {s.ada.ID(), uuid.New()},
		"another's":       {uuid.New(), signOn.ID()},
		"not from one":    {s.ada.ID(), signOn.ID()},
	} {
		if err := s.service.SignOutOf(t.Context(), of[0], of[1]); err != nil || !signOn.Open(now) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// meanwhileCodes runs then as a code's reservation is read.
type meanwhileCodes struct {
	authCodes
	then func()
}

func (m *meanwhileCodes) SessionOf(ctx context.Context, digest [sha256.Size]byte) (uuid.UUID, error) {
	if then := m.then; then != nil {
		m.then = nil
		then()
	}
	return m.authCodes.SessionOf(ctx, digest)
}

// A second use that arrives while the first is still starting its session
// calls it off.
func TestCodeUsedTwiceAtOnce(t *testing.T) {
	s := signOnSetup(t)
	signOn, _ := s.signOn(t)
	codes := &meanwhileCodes{authCodes: authCodes{}}
	s.service.AuthCodes = codes
	c := s.code(t, signOn, appID)
	codes.then = func() {
		if _, err := s.service.Exchange(context.Background(), c); !errors.Is(err, oauth.ErrInvalidGrant) {
			t.Errorf("the second use: %v", err)
		}
	}
	if _, err := s.service.Exchange(t.Context(), c); !errors.Is(err, oauth.ErrInvalidGrant) {
		t.Errorf("the first use: %v", err)
	}
}

type signingTx struct{ failure error }

func (tx *signingTx) Tx(ctx context.Context, fn func(context.Context) error) error {
	tx.failure = fn(ctx)
	return tx.failure
}

type failedIDs struct{}

func (failedIDs) IssueID(context.Context, sessions.IDToken) (string, error) {
	return "", errors.New("ID signer down")
}

func TestSigningFailureAbortsSessionTransaction(t *testing.T) {
	t.Run("access", func(t *testing.T) {
		s := signOnSetup(t)
		tx := new(signingTx)
		s.service.Tx = tx
		s.service.Issuer = issuer{fail: true}
		tok, err := s.service.Login(t.Context(), adaSignsIn)
		if err == nil || !errors.Is(err, tx.failure) || tok != (sessions.Tokens{}) {
			t.Fatalf("login error %v, transaction error %v", err, tx.failure)
		}
	})
	t.Run("ID", func(t *testing.T) {
		s := signOnSetup(t)
		ss, _ := s.signOn(t)
		code := s.code(t, ss, appID, oauth.ScopeOpenID)
		tx := new(signingTx)
		s.service.Tx = tx
		s.service.IDs = failedIDs{}
		granted, err := s.service.Exchange(t.Context(), code)
		if err == nil || !errors.Is(err, tx.failure) || granted.Tokens != (sessions.Tokens{}) {
			t.Fatalf("exchange error %v, transaction error %v", err, tx.failure)
		}
	})
}
