//go:build integration

package ward

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path"
	"strings"
	"sync"
	"testing"
	"time"
	"uuid"

	"github.com/luminyra/cask"
	"github.com/luminyra/cask/casktest"
	"github.com/luminyra/dove/outbox"
	"github.com/luminyra/ward/internal/adapter/beacon"
	"github.com/luminyra/ward/internal/adapter/persistence"
	"github.com/luminyra/ward/internal/adapter/persistence/migrations"
	"github.com/luminyra/ward/internal/application/admission"
	"github.com/luminyra/ward/internal/domain/app"
	"github.com/luminyra/ward/internal/domain/user"
)

// fakeBeacon grants one reservation per request and confirms each once.
type fakeBeacon struct {
	mu sync.Mutex
	// fail, if set, answers an action in place of Beacon; done says that Beacon
	// had carried it out by then.
	fail      func(w http.ResponseWriter, action string) (failed, done bool)
	held      map[string]string // the user of each reservation
	confirmed map[string]string
	calls     map[string]int
	// saw checks what is true when a confirmation arrives.
	saw func(userID string)
}

func (b *fakeBeacon) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	b.mu.Lock()
	defer b.mu.Unlock()
	action := path.Base(r.URL.Path)
	b.calls[action]++
	var in map[string]string
	_ = json.NewDecoder(r.Body).Decode(&in)
	failed, done := false, false
	if b.fail != nil {
		failed, done = b.fail(w, action)
	}
	if failed && !done {
		return
	}
	answer := `{"ok":true}`
	switch action {
	case "reserve":
		id := "r-" + in["requestId"]
		b.held[id], answer = in["requestId"], `{"reservationId":"`+id+`"}`
	case "confirm":
		b.saw(in["userId"])
		if b.held[in["reservationId"]] != in["userId"] {
			w.WriteHeader(http.StatusConflict)
			answer = `{"error":"invitation conflict"}`
			break
		}
		b.confirmed[in["reservationId"]] = in["userId"]
	case "release":
		delete(b.held, in["reservationId"])
	}
	if !failed {
		_, _ = io.WriteString(w, answer)
	}
}

func (b *fakeBeacon) set(fail func(w http.ResponseWriter, action string) (failed, done bool)) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.fail = fail
}

func (b *fakeBeacon) count(action string) int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.calls[action]
}

func (b *fakeBeacon) confirmedFor(id uuid.UUID) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.confirmed["r-"+id.String()] == id.String()
}

// down answers as a proxy does whose Beacon is gone.
func down(action string) func(http.ResponseWriter, string) (bool, bool) {
	return func(w http.ResponseWriter, got string) (bool, bool) {
		if got != action {
			return false, false
		}
		w.WriteHeader(http.StatusBadGateway)
		return true, false
	}
}

// inviting is ward's side of an invite_only app: its database, and Beacon.
type inviting struct {
	db     *cask.DB
	app    *app.App
	beacon *fakeBeacon
	client *beacon.Client
	users  *persistence.UserRepository
	logs   *syncBuffer
}

func newInviting(t *testing.T) *inviting {
	t.Helper()
	db := casktest.Open(t, "WARD_TEST_DATABASE_URL", migrations.FS)
	a, err := app.New(uuid.NewV7(), "Shop", time.Now())
	if err == nil {
		err = a.SetAdmission(app.InviteOnly)
	}
	if err == nil {
		err = persistence.NewAppRepository(db).Add(t.Context(), a)
	}
	if err != nil {
		t.Fatal(err)
	}
	s := &inviting{db: db, app: a, users: persistence.NewUserRepository(db), logs: &syncBuffer{}}
	s.beacon = &fakeBeacon{held: map[string]string{}, confirmed: map[string]string{}, calls: map[string]int{}, saw: func(id string) {
		// Another connection sees the account: it is committed.
		if parsed, err := uuid.Parse(id); err != nil || !s.exists(t, parsed) {
			t.Errorf("confirmed %s before the account was committed", id)
		}
	}}
	server := httptest.NewServer(s.beacon)
	t.Cleanup(server.Close)
	if s.client, err = beacon.New(server.URL, `{"`+a.ID().String()+`":"key"}`); err != nil {
		t.Fatal(err)
	}
	return s
}

// box is the outbox of one ward process.
func (s *inviting) box(t *testing.T) invitationOutbox {
	t.Helper()
	box, err := outbox.New(s.db.Pool(), outbox.Config{Table: invitationTable, Dialect: outbox.Postgres})
	if err != nil {
		t.Fatal(err)
	}
	return invitationOutbox{box}
}

func (s *inviting) relay(t *testing.T, box invitationOutbox) {
	t.Helper()
	relay := newInvitationRelay(box, s.client, slog.New(slog.NewTextHandler(s.logs, nil)))
	if err := relay.Start(t.Context()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := relay.Shutdown(context.Background()); err != nil {
			t.Error(err)
		}
	})
}

func (s *inviting) signUp(t *testing.T, tx admission.Transactor, box invitationOutbox, address string) (uuid.UUID, error) {
	t.Helper()
	email, err := user.ParseEmail(address)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	u, err := user.Import(uuid.NewV7(), s.app.PoolID(), []user.Claim{{Identifier: email.Identifier(), VerifiedAt: &now}}, "", "", now)
	if err != nil {
		t.Fatal(err)
	}
	invites := beacon.NewInvitations(s.client, s.db, box.TxPublisher(s.db.TxOf), box.Wake)
	return u.ID(), admission.Create(t.Context(), tx, invites, admission.SignUp{App: s.app, Code: "code", UserID: u.ID(), Holder: address},
		func(ctx context.Context) error { return s.users.Add(ctx, u) })
}

func (s *inviting) exists(t *testing.T, id uuid.UUID) bool {
	t.Helper()
	_, err := s.users.Get(context.WithoutCancel(t.Context()), id)
	if err != nil && !errors.Is(err, user.ErrNotFound) {
		t.Error(err)
	}
	return err == nil
}

// rows counts the confirmations that wait, and those given up.
func (s *inviting) rows(t *testing.T) (waiting, dead int) {
	t.Helper()
	if err := s.db.Pool().QueryRowContext(t.Context(), `SELECT count(*) FILTER (WHERE dead IS NULL), count(dead) FROM invitation_outbox`).Scan(&waiting, &dead); err != nil {
		t.Fatal(err)
	}
	return waiting, dead
}

func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for deadline := time.Now().Add(20 * time.Second); !ok(); time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("never: %s", what)
		}
	}
}

func (s *inviting) settled(t *testing.T, id uuid.UUID) {
	t.Helper()
	eventually(t, "the invitation is confirmed and its row gone", func() bool {
		waiting, dead := s.rows(t)
		return s.beacon.confirmedFor(id) && waiting+dead == 0
	})
	if !s.exists(t, id) {
		t.Fatal("the account is gone")
	}
}

func TestInvitationsAreConfirmedAfterTheAccount(t *testing.T) {
	for name, fail := range map[string]func(w http.ResponseWriter, action string) (bool, bool){
		"at once":     nil,
		"beacon down": down("confirm"),
		// Beacon spends the use, and the connection breaks before it says so.
		"confirm reply lost": func(w http.ResponseWriter, action string) (bool, bool) {
			if action != "confirm" {
				return false, false
			}
			w.WriteHeader(http.StatusBadGateway)
			return true, true
		},
	} {
		t.Run(name, func(t *testing.T) {
			s := newInviting(t)
			s.beacon.set(fail)
			box := s.box(t)
			s.relay(t, box)
			id, err := s.signUp(t, s.db, box, "ada@example.test")
			if err != nil {
				t.Fatal(err)
			}
			if fail != nil {
				eventually(t, "a confirmation is tried", func() bool { return s.beacon.count("confirm") >= 2 })
				if waiting, dead := s.rows(t); waiting != 1 || dead != 0 {
					t.Fatalf("%d waiting, %d dead", waiting, dead)
				}
				s.beacon.set(nil)
			}
			s.settled(t, id)
			if n := s.beacon.count("release"); n != 0 {
				t.Fatalf("%d releases", n)
			}
		})
	}
}

// ward dies between the commit and the confirmation; the next one confirms.
func TestACrashAfterTheCommitLosesNoConfirmation(t *testing.T) {
	s := newInviting(t)
	id, err := s.signUp(t, s.db, s.box(t), "ada@example.test") // no relay runs
	if err != nil {
		t.Fatal(err)
	}
	if waiting, _ := s.rows(t); waiting != 1 || s.beacon.count("confirm") != 0 {
		t.Fatalf("%d waiting, %d confirmed", waiting, s.beacon.count("confirm"))
	}
	s.relay(t, s.box(t))
	s.settled(t, id)
}

// lostCommit is a database whose reply to COMMIT never arrives.
type lostCommit struct{ *cask.DB }

func (d lostCommit) Tx(ctx context.Context, fn func(context.Context) error) error {
	return errors.Join(d.DB.Tx(ctx, fn), errors.New("connection reset"))
}

func TestALostCommitReplyReleasesNothing(t *testing.T) {
	s := newInviting(t)
	box := s.box(t)
	id, err := s.signUp(t, lostCommit{s.db}, box, "ada@example.test")
	if err == nil || s.beacon.count("release") != 0 {
		t.Fatalf("%v, %d releases", err, s.beacon.count("release"))
	}
	s.relay(t, box)
	s.settled(t, id)
}

func TestARolledBackAccountGivesItsInvitationBack(t *testing.T) {
	s := newInviting(t)
	box := s.box(t)
	if _, err := s.signUp(t, s.db, box, "ada@example.test"); err != nil {
		t.Fatal(err)
	}
	id, err := s.signUp(t, s.db, box, "ada@example.test")
	if !errors.Is(err, user.ErrEmailTaken) || s.beacon.count("release") != 1 || s.exists(t, id) {
		t.Fatalf("%v, %d releases", err, s.beacon.count("release"))
	}
	if waiting, dead := s.rows(t); waiting != 1 || dead != 0 {
		t.Fatalf("%d waiting, %d dead", waiting, dead)
	}
}

// A final refusal leaves the account, and a row that says what happened.
func TestARefusedConfirmationIsKeptForTheOperator(t *testing.T) {
	s := newInviting(t)
	box := s.box(t)
	id, err := s.signUp(t, s.db, box, "ada@example.test")
	if err != nil {
		t.Fatal(err)
	}
	s.beacon.mu.Lock()
	clear(s.beacon.held) // someone else got the use
	s.beacon.mu.Unlock()
	s.relay(t, box)
	eventually(t, "the refusal is kept", func() bool { _, dead := s.rows(t); return dead == 1 })
	var reason string
	if err := s.db.Pool().QueryRowContext(t.Context(), `SELECT last_error FROM invitation_outbox`).Scan(&reason); err != nil {
		t.Fatal(err)
	}
	for _, where := range []string{reason, s.logs.String()} {
		if !strings.Contains(where, id.String()) || !strings.Contains(where, "invitation conflict") {
			t.Errorf("not told: %q", where)
		}
	}
	if !s.exists(t, id) || !strings.Contains(s.logs.String(), "level=ERROR") {
		t.Fatal("the account is gone, or nobody was told")
	}
}

// A Beacon that takes its time holds no database connection.
func TestASlowBeaconHoldsNoConnection(t *testing.T) {
	s := newInviting(t)
	var busy []int
	slow := func(http.ResponseWriter, string) (bool, bool) {
		time.Sleep(100 * time.Millisecond)
		busy = append(busy, s.db.Pool().Stats().InUse)
		return false, false
	}
	s.beacon.saw = func(string) {}
	s.beacon.set(slow)
	box := s.box(t)
	s.relay(t, box)
	id, err := s.signUp(t, s.db, box, "ada@example.test")
	if err != nil {
		t.Fatal(err)
	}
	s.settled(t, id)
	s.beacon.mu.Lock()
	defer s.beacon.mu.Unlock()
	// The test itself may be counting rows while a confirmation is under way.
	if len(busy) != 2 || busy[0] != 0 || busy[1] > 1 {
		t.Fatalf("connections in use during the calls: %v", busy)
	}
}
