package accounts_test

import (
	"context"
	"crypto/sha256"
	"errors"
	"maps"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"
	"uuid"

	"github.com/luminyra/ward/internal/application/accounts"
	"github.com/luminyra/ward/internal/domain/activity"
	"github.com/luminyra/ward/internal/domain/app"
	"github.com/luminyra/ward/internal/domain/factor/factortest"
	"github.com/luminyra/ward/internal/domain/identity/identitytest"
	"github.com/luminyra/ward/internal/domain/passkey/passkeytest"
	"github.com/luminyra/ward/internal/domain/session"
	"github.com/luminyra/ward/internal/domain/user"
	"github.com/luminyra/ward/pkg/clock"
)

var now = time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)

// world keeps users, tokens and mail in memory. Its transactions roll back:
// a failed Tx restores what it found.
type world struct {
	t   *testing.T
	app *app.App
	// other is an app with a pool of its own.
	other  *app.App
	users  map[uuid.UUID]*user.User
	tokens map[[sha256.Size]byte]*user.LinkToken
	mail   []accounts.Mail
	events []*activity.Event
	ended  []uuid.UUID
	// open holds the sessions that signedIn started.
	open map[uuid.UUID]*session.Session
	// kept is the session the last end spared, and reason why it ended the
	// others.
	kept   uuid.UUID
	reason session.EndReason
	hashes int
	// inTx is true while a transaction runs, and hashedInTx records a hash
	// made during one.
	inTx, hashedInTx bool
	// onHash, if set, runs as a password is hashed.
	onHash func()
	// throttled records the accounts the use cases asked about.
	throttled []string
	// guessed records the accounts whose password was tried.
	guessed  []string
	factors  *factortest.Memory
	passkeys *passkeytest.Memory
	links    *identitytest.Memory
	// fail makes the named operation return its error.
	fail map[string]error
}

func newWorld(t *testing.T) *world {
	a := app.Restore(uuid.NewV7(), "Shop", nil, app.EmailLinks{
		VerifyEmail: "https://shop.example.com/verify", ResetPassword: "https://shop.example.com/reset?lang=en",
		ChangeEmail: "https://shop.example.com/email",
	}, now)
	other := app.Restore(uuid.NewV7(), "Blog", nil, app.EmailLinks{}, now)
	return &world{t: t, app: a, other: other, users: map[uuid.UUID]*user.User{}, open: map[uuid.UUID]*session.Session{}, tokens: map[[sha256.Size]byte]*user.LinkToken{}, factors: factortest.New(), passkeys: passkeytest.NewMemory(), links: identitytest.NewMemory(), fail: map[string]error{}}
}

func (w *world) service() *accounts.Service { return w.serviceAt(now) }

// serviceAt is service with the clock stopped at t.
func (w *world) serviceAt(t time.Time) *accounts.Service {
	return &accounts.Service{
		Users: users{w}, Apps: apps{w}, Tokens: tokens{w}, Sessions: sessions{w}, Hasher: hasher{w},
		Mailer: mailer{w}, Events: events{w}, Breaches: breaches{}, Throttle: throttle{w}, Guesses: guesses{w}, Factors: w.factors, Pending: w.factors.Pending(), Passkeys: w.passkeys, PasskeyChallenges: w.passkeys.Challenges(), Identities: w.links, Tx: w, Clock: clock.Fixed(t),
	}
}

func (w *world) operator() *accounts.Operator {
	return &accounts.Operator{Users: users{w}, Apps: apps{w}, Sessions: sessions{w}, Tokens: tokens{w}, Events: events{w}, Factors: w.factors, Pending: w.factors.Pending(), Passkeys: w.passkeys, Identities: w.links, Mailer: mailer{w}, Hashes: hasher{w}, Hasher: hasher{w}, Breaches: breaches{}, Tx: w, Clock: clock.Fixed(now)}
}

func (w *world) Tx(ctx context.Context, fn func(context.Context) error) error {
	users, toks, mail, happened := maps.Clone(w.users), maps.Clone(w.tokens), slices.Clone(w.mail), slices.Clone(w.events)
	restore, restoreKeys, restoreLinks := w.factors.Snapshot(), w.passkeys.Snapshot(), w.links.Snapshot()
	w.inTx = true
	err := fn(ctx)
	w.inTx = false
	if err != nil {
		w.users, w.tokens, w.mail, w.events = users, toks, mail, happened
		restore()
		restoreKeys()
		restoreLinks()
		return err
	}
	return nil
}

// exposedPassword is the one password that breaches knows.
const exposedPassword = "password1234567"

type breaches struct{}

func (breaches) Breached(_ context.Context, password string) bool { return password == exposedPassword }

// register adds a user directly.
func (w *world) register(address string, status user.Status, verified bool) *user.User {
	var at *time.Time
	if verified {
		at = &now
	}
	claims := []user.Claim{{Identifier: user.RestoreEmail(address).Identifier(), VerifiedAt: at}}
	u := user.Restore(uuid.NewV7(), w.app.PoolID(), claims, "", "hashed:old password", status, now)
	w.users[u.ID()] = u
	return u
}

// lastLinkToken returns the token in the last mail's link, and checks the
// mail went to ada@example.test with the template.
func (w *world) lastLinkToken(template accounts.Template) string {
	const to = "ada@example.test"
	w.t.Helper()
	if len(w.mail) == 0 {
		w.t.Fatal("no mail was sent")
	}
	m := w.mail[len(w.mail)-1]
	if m.To != to || m.Template != template || m.AppName != "Shop" {
		w.t.Fatalf("got %+v, want %s to %s", m, template, to)
	}
	lifetimes := map[accounts.Template]time.Duration{accounts.VerifyEmailMail: 24 * time.Hour, accounts.ResetPasswordMail: time.Hour}
	if m.LinkLifetime != lifetimes[template] {
		w.t.Fatalf("%s link lasts %v, want %v", template, m.LinkLifetime, lifetimes[template])
	}
	u, err := url.Parse(m.Link)
	if err != nil || u.Query().Get("token") == "" {
		w.t.Fatalf("mail link %q has no token", m.Link)
	}
	return u.Query().Get("token")
}

type users struct{ *world }

func (r users) Add(ctx context.Context, u *user.User) error {
	if err := r.fail["users.add"]; err != nil {
		return err
	}
	if err := taken(r.users, u); err != nil {
		return err
	}
	r.users[u.ID()] = u
	return nil
}

func (r users) Get(_ context.Context, id uuid.UUID) (*user.User, error) {
	if u, ok := r.users[id]; ok {
		return u, nil
	}
	return nil, user.ErrNotFound
}

// taken reports an identifier of u that another user of its pool has.
func taken(all map[uuid.UUID]*user.User, u *user.User) error {
	errs := map[user.Kind]error{user.EmailKind: user.ErrEmailTaken, user.UsernameKind: user.ErrUsernameTaken, user.PhoneKind: user.ErrPhoneTaken}
	for _, c := range u.Claims() {
		for id, o := range all {
			if id != u.ID() && o.PoolID() == u.PoolID() && has(o, c.Identifier) {
				return errs[c.Kind()]
			}
		}
	}
	return nil
}

func has(u *user.User, id user.Identifier) bool {
	return slices.ContainsFunc(u.Claims(), func(c user.Claim) bool { return c.Kind() == id.Kind() && c.Key() == id.Key() })
}

func (r users) Find(_ context.Context, poolID uuid.UUID, id user.Identifier) (*user.User, error) {
	if err := r.fail["users.find"]; err != nil {
		return nil, err
	}
	for _, u := range r.users {
		if u.PoolID() == poolID && has(u, id) {
			return u, nil
		}
	}
	return nil, user.ErrNotFound
}

// Update works on a copy, so a failed fn changes nothing.
func (r users) Lock(ctx context.Context, id uuid.UUID) (*user.User, error) {
	if err := r.fail["users.lock"]; err != nil {
		return nil, err
	}
	return r.Get(ctx, id)
}

func (r users) Update(ctx context.Context, id uuid.UUID, fn func(*user.User) error) error {
	u, err := r.Get(ctx, id)
	if err != nil {
		return err
	}
	c := *u
	if err := fn(&c); err != nil {
		return err
	}
	if err := taken(r.users, &c); err != nil {
		return err
	}
	r.users[id] = &c
	return nil
}

// List returns users by ID, which is by age for UUIDv7.
func (r users) List(_ context.Context, poolID uuid.UUID, page user.Page) ([]*user.User, error) {
	if err := r.fail["users.list"]; err != nil {
		return nil, err
	}
	var found []*user.User
	for _, u := range r.users {
		if u.PoolID() == poolID && u.ID().Compare(page.After) > 0 &&
			(page.Identifier.IsZero() || has(u, page.Identifier)) {
			found = append(found, u)
		}
	}
	slices.SortFunc(found, func(a, b *user.User) int { return a.ID().Compare(b.ID()) })
	return found[:min(len(found), page.Limit)], nil
}

func (r users) Delete(_ context.Context, id uuid.UUID) error {
	if _, ok := r.users[id]; !ok {
		return user.ErrNotFound
	}
	delete(r.users, id)
	maps.DeleteFunc(r.tokens, func(_ [sha256.Size]byte, t *user.LinkToken) bool { return t.UserID() == id })
	return nil
}

type tokens struct{ *world }

func (r tokens) Replace(_ context.Context, t *user.LinkToken) error {
	for d, other := range r.tokens {
		if other.UserID() == t.UserID() && other.Purpose() == t.Purpose() {
			delete(r.tokens, d)
		}
	}
	r.tokens[t.Digest()] = t
	return nil
}

func (r tokens) Find(_ context.Context, digest [sha256.Size]byte, purpose user.Purpose) (*user.LinkToken, error) {
	t, ok := r.tokens[digest]
	if !ok || t.Purpose() != purpose {
		return nil, user.ErrInvalidLinkToken
	}
	return t, nil
}

func (r tokens) Take(ctx context.Context, digest [sha256.Size]byte, purpose user.Purpose) (*user.LinkToken, error) {
	t, err := r.Find(ctx, digest, purpose)
	if err == nil {
		delete(r.tokens, digest)
	}
	return t, err
}

func (r tokens) DeleteAllOfUser(_ context.Context, userID uuid.UUID) error {
	if err := r.fail["tokens.delete"]; err != nil {
		return err
	}
	maps.DeleteFunc(r.tokens, func(_ [sha256.Size]byte, t *user.LinkToken) bool { return t.UserID() == userID })
	return nil
}

type apps struct{ *world }

func (r apps) Add(context.Context, *app.App) error { return errors.New("not used") }

func (r apps) Get(_ context.Context, id uuid.UUID) (*app.App, error) {
	if err := r.fail["apps.get"]; err != nil {
		return nil, err
	}
	switch id {
	case r.app.ID():
		return r.app, nil
	case r.other.ID():
		return r.other, nil
	}
	return nil, app.ErrNotFound
}

func (r apps) Update(context.Context, uuid.UUID, func(*app.App) error) error {
	return errors.New("not used")
}

func (r apps) Delete(context.Context, uuid.UUID, func(*app.App) error) error {
	return errors.New("not used")
}

type mailer struct{ *world }

func (m mailer) Send(_ context.Context, mail accounts.Mail) error {
	if err := m.fail["mail"]; err != nil {
		return err
	}
	m.mail = append(m.mail, mail)
	return nil
}

type hasher struct{ *world }

func (h hasher) Hash(_ context.Context, password string) (string, error) {
	h.hashes++
	h.hashedInTx = h.hashedInTx || h.inTx
	if h.onHash != nil {
		h.onHash()
	}
	if err := h.fail["hash"]; err != nil {
		return "", err
	}
	return "hashed:" + password, nil
}

func (h hasher) Verify(_ context.Context, password, encoded string) (bool, bool, error) {
	if h.onHash != nil {
		h.onHash()
	}
	if err := h.fail["verify"]; err != nil {
		return false, false, err
	}
	return encoded == "hashed:"+password, false, nil
}

// Supported accepts the hashes that Hash makes.
func (h hasher) Supported(encoded string) bool { return strings.HasPrefix(encoded, "hashed:") }

type sessions struct{ *world }

func (s sessions) EndAllOfUser(_ context.Context, userID, keep uuid.UUID, _ time.Time, reason session.EndReason) ([]*session.Session, error) {
	if err := s.fail["sessions"]; err != nil {
		return nil, err
	}
	s.ended = append(s.ended, userID)
	s.kept, s.reason = keep, reason
	return nil, nil
}

func (s sessions) EndAllOfDeleted(ctx context.Context, userID uuid.UUID, now time.Time) ([]*session.Session, error) {
	return s.EndAllOfUser(ctx, userID, uuid.UUID{}, now, session.UserDeleted)
}

func (s sessions) Get(_ context.Context, id uuid.UUID) (*session.Session, error) {
	if err := s.fail["sessions.get"]; err != nil {
		return nil, err
	}
	if found, ok := s.open[id]; ok {
		return found, nil
	}
	return nil, session.ErrNotFound
}

// guesses allows every try, unless "guesses" is to fail.
type guesses struct{ *world }

func (l guesses) Allow(_ context.Context, _ uuid.UUID, id user.Identifier) error {
	l.guessed = append(l.guessed, id.String())
	return l.fail["guesses"]
}

// throttle allows every call, unless "throttle" is to fail.
type throttle struct{ *world }

func (l throttle) Allow(_ context.Context, _ uuid.UUID, id user.Identifier) error {
	l.throttled = append(l.throttled, id.String())
	return l.fail["throttle"]
}

type events struct{ *world }

func (r events) Add(_ context.Context, e *activity.Event) error {
	if err := r.fail["events"]; err != nil {
		return err
	}
	r.events = append(r.events, e)
	return nil
}

func (r events) ListOfUser(_ context.Context, userID uuid.UUID, page activity.Page) ([]*activity.Event, error) {
	var found []*activity.Event
	for _, e := range slices.Backward(r.events) {
		if e.UserID == userID && (page.Before == (uuid.UUID{}) || e.ID.Compare(page.Before) < 0) {
			found = append(found, e)
		}
	}
	return found[:min(len(found), page.Limit)], nil
}

func (r events) DeleteBefore(context.Context, time.Time) (int64, error) {
	return 0, errors.New("not used")
}

// happened returns the kinds of the events recorded, oldest first.
func (w *world) happened() []activity.Kind {
	var kinds []activity.Kind
	for _, e := range w.events {
		kinds = append(kinds, e.Kind)
	}
	return kinds
}
