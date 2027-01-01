package sessions

import (
	"context"
	"errors"
	"time"
	"uuid"

	"github.com/luminyra/seal"
	"github.com/luminyra/veto"
	"github.com/luminyra/ward/internal/application/admission"
	"github.com/luminyra/ward/internal/application/codes"
	"github.com/luminyra/ward/internal/application/proof"
	"github.com/luminyra/ward/internal/domain/activity"
	"github.com/luminyra/ward/internal/domain/app"
	"github.com/luminyra/ward/internal/domain/challenge"
	"github.com/luminyra/ward/internal/domain/session"
	"github.com/luminyra/ward/internal/domain/user"
)

// CodeCredentials sign in with a code that SendCode sent.
type CodeCredentials struct {
	InviteCode  string
	AppID       uuid.UUID
	ChallengeID string
	Code        string
	Device      session.Device
	// ExistingOnly makes no account: the person is signing in to theirs.
	ExistingOnly bool
}

// ErrNoAccount reports that no account has the address or number that a code
// proved, and that none was made, as ExistingOnly asks.
var ErrNoAccount = errors.New("sessions: no account has the identifier")

var deliverable = veto.NewRule("UNDELIVERABLE", "must be an email address or a phone number",
	func(kind user.Kind) bool { return kind != user.UsernameKind })

// sendFloor is the least time SendCode takes. Whether it sends a code, and
// to what account, shows in the work it does, and waiting out the floor hides
// the difference.
const sendFloor = 250 * time.Millisecond

// SendCode mails or texts a one-time code that SignInWithCode takes to the
// address or number. It sends none to an account that is disabled, or whose
// address or number does not sign it in, as user.User.SignsInByCode says, nor
// to one without an account that the app does not sign up; the answer is the
// same. It fails with app.ErrMethodDisabled when the app does
// not sign in by code, and with codes.ErrNoTexts.
func (s *Service) SendCode(ctx context.Context, appID uuid.UUID, identifier string) (codes.Sent, error) {
	id, err := user.ParseIdentifier(identifier)
	if err == nil {
		err = veto.Field("identifier", id.Kind(), deliverable)
	}
	if err != nil {
		return codes.Sent{}, err
	}
	a, err := s.codeApp(ctx, appID)
	if err != nil {
		return codes.Sent{}, err
	}
	wait := seal.TimingFloor(sendFloor)
	sent, err := s.sendCode(ctx, a, id)
	if cut := wait(ctx); cut != nil {
		return codes.Sent{}, cut
	}
	return sent, err
}

func (s *Service) sendCode(ctx context.Context, a *app.App, id user.Identifier) (codes.Sent, error) {
	r := codes.Request{App: a, Purpose: challenge.SignIn, To: id}
	u, err := s.Users.Find(ctx, a.PoolID(), id)
	switch {
	case errors.Is(err, user.ErrNotFound):
		r.Withhold = a.Admission() == app.Closed || !a.SignsUp(id.Kind())
	case err != nil:
		return codes.Sent{}, err
	default:
		// The code goes to the account's own spelling of it.
		if held, ok := u.Claim(id.Kind()); ok {
			r.To = held.Identifier
		}
		// A disabled account gets one, to learn of it with the code.
		r.Withhold = !u.SignsInByCode(r.To)
	}
	return s.Codes.Send(ctx, r)
}

// SignInWithCode signs in the account of the address or number that the code
// was sent to, making the account first if there is none and the app signs
// them up. Entering the code proves the address or number: if it was not
// proven before, whatever password the account had goes, with its sessions,
// since someone else may have set it. It fails with challenge.ErrInvalidCode,
// with ErrNoAccount, and as Login does for a disabled account and when the
// policy refuses.
func (s *Service) SignInWithCode(ctx context.Context, c CodeCredentials) (Tokens, error) {
	if err := veto.All(
		veto.Field("challenge_id", c.ChallengeID, veto.Required),
		veto.Field("code", c.Code, veto.Required),
		veto.Field("device", c.Device, session.Device.Validate),
	); err != nil {
		return Tokens{}, err
	}
	a, err := s.codeApp(ctx, c.AppID)
	if err != nil {
		return Tokens{}, err
	}
	used, err := s.Codes.Check(ctx, a, c.ChallengeID, challenge.SignIn, c.Code)
	if errors.Is(err, challenge.ErrInvalidCode) && used != nil {
		return Tokens{}, errors.Join(err, s.wrongCode(ctx, a, used.To()))
	}
	if err != nil {
		return Tokens{}, err
	}
	u, err := s.account(ctx, a, used.To(), c.ExistingOnly, c.InviteCode)
	if err != nil {
		return Tokens{}, err
	}
	t, err := s.open(ctx, a, uuid.NewV7(), u.ID(), c.Device, firstFactor, func(ctx context.Context, current *user.User) (*user.User, error) {
		return s.prove(ctx, current, used.To())
	})
	if errors.Is(err, session.ErrInvalidCredentials) && !isDisabled(err) {
		return Tokens{}, challenge.ErrInvalidCode
	}
	return t, err
}

// isDisabled reports whether err says that the account is disabled.
func isDisabled(err error) bool {
	_, ok := errors.AsType[*session.DisabledError](err)
	return ok
}

// wrongCode records a failed sign-in on the account, if any, that the code
// was sent to.
func (s *Service) wrongCode(ctx context.Context, a *app.App, id user.Identifier) error {
	u, err := s.Users.Find(ctx, a.PoolID(), id)
	if errors.Is(err, user.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	return s.record(ctx, u.ID(), activity.SignInFailed)
}

// codeApp returns the app if it signs in by code.
func (s *Service) codeApp(ctx context.Context, appID uuid.UUID) (*app.App, error) {
	a, err := s.Apps.Get(ctx, appID)
	if err == nil && !a.SignsIn(app.Code) {
		err = app.ErrMethodDisabled
	}
	return a, err
}

// account returns the pool's account with the identifier, making one if the
// app signs its kind up.
func (s *Service) account(ctx context.Context, a *app.App, id user.Identifier, existingOnly bool, invite string) (*user.User, error) {
	u, err := s.Users.Find(ctx, a.PoolID(), id)
	if !errors.Is(err, user.ErrNotFound) {
		return u, err
	}
	if existingOnly {
		return nil, ErrNoAccount
	}
	if !a.SignsUp(id.Kind()) {
		return nil, challenge.ErrInvalidCode
	}
	now := s.Clock.Now()
	u, err = user.Import(uuid.NewV7(), a.PoolID(), []user.Claim{{Identifier: id, VerifiedAt: &now}}, "", "", now)
	if err != nil {
		return nil, err
	}
	if err := user.GiveUsername(ctx, s.Users, u, a.UsernamePolicy()); err != nil {
		return nil, err
	}
	err = admission.Create(ctx, s.Tx, s.Invitations, admission.SignUp{App: a, Code: invite, UserID: u.ID(), Holder: admission.Holder(id)}, func(ctx context.Context) error {
		if err := s.Users.Add(ctx, u); err != nil {
			return err
		}
		return s.record(ctx, u.ID(), activity.Registered)
	})
	// Another sign-up may have taken it since the look above.
	if errors.Is(err, user.ErrEmailTaken) || errors.Is(err, user.ErrPhoneTaken) {
		return s.Users.Find(ctx, a.PoolID(), id)
	}
	return u, err
}

// prove marks the identifier the user just showed to be theirs as verified,
// if it was not. It refuses one that does not sign the account in. Call it
// under the user's lock.
func (s *Service) prove(ctx context.Context, u *user.User, id user.Identifier) (*user.User, error) {
	// The account may have changed since the code was sent.
	if !u.SignsInByCode(id) {
		return nil, session.ErrInvalidCredentials
	}
	if held, _ := u.Claim(id.Kind()); held.VerifiedAt != nil {
		return u, nil
	}
	return proof.Taker{
		Users: s.Users, Factors: s.Factors, Passkeys: s.Passkeys, Identities: s.Identities,
		Sessions: s.Sessions, Links: s.Links, Events: s.Events, Clock: s.Clock,
	}.Take(ctx, u, id)
}
