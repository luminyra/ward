// Package codes sends one-time codes and checks them.
package codes

import (
	"context"
	"errors"
	"time"
	"uuid"

	"github.com/luminyra/ward/internal/domain/app"
	"github.com/luminyra/ward/internal/domain/challenge"
	"github.com/luminyra/ward/internal/domain/user"
	"github.com/luminyra/ward/pkg/clock"
)

// ErrNoTexts reports that ward has nowhere to send text messages.
var ErrNoTexts = errors.New("codes: no way to send text messages")

// Message carries a code to its destination.
type Message struct {
	AppID   uuid.UUID
	AppName string
	To      user.Identifier
	Code    string
	// Lifetime is how long the code works.
	Lifetime time.Duration
	Purpose  challenge.Purpose
}

// PhoneChanged is the purpose of the notice to a number that its account
// left. The message carries no code.
const PhoneChanged challenge.Purpose = "phone_changed"

// Sender queues a message. Inside a Transactor's transaction it is sent only
// if the transaction commits.
type Sender interface {
	SendCode(ctx context.Context, m Message) error
}

// Throttle refuses a call when its destination has had too many.
type Throttle interface {
	Allow(ctx context.Context, a *app.App, id user.Identifier) error
}

// Budget refuses a text when whoever asks, or the app, has caused too many.
// userID is the signed-in user who asks, or zero.
type Budget interface {
	Allow(ctx context.Context, a *app.App, userID uuid.UUID) error
}

// Transactor runs fn in one transaction, which the repositories join through
// fn's context.
type Transactor interface {
	Tx(ctx context.Context, fn func(ctx context.Context) error) error
}

// Service issues and checks codes. All fields are required but Text.
type Service struct {
	Challenges challenge.Repository
	// Mail sends codes to email addresses, and Text to phone numbers. A nil
	// Text sends none.
	Mail Sender
	Text Sender
	// Sends limits the codes to one destination, Texts the text messages that
	// one source and one app cause, and Guesses the entries of codes sent to
	// one destination.
	Sends   Throttle
	Texts   Budget
	Guesses Throttle
	Tx      Transactor
	Clock   clock.Clock
}

// Request asks for a code.
type Request struct {
	App     *app.App
	Purpose challenge.Purpose
	// To is an email address or a phone number.
	To user.Identifier
	// UserID is the signed-in user who asks, or zero.
	UserID uuid.UUID
	// Withhold keeps the code unsent, for a destination that is to get none,
	// while the answer stays the same as for one that is.
	Withhold bool
}

// Sent names a code on its way.
type Sent struct {
	ChallengeID uuid.UUID
	ExpiresAt   time.Time
}

// Send makes a challenge and sends its code. It fails with ErrNoTexts for a
// phone number when ward cannot text, and with the error of a limit that is
// reached.
func (s *Service) Send(ctx context.Context, r Request) (Sent, error) {
	sender := s.Mail
	if r.To.Kind() == user.PhoneKind {
		sender = s.Text
		if sender == nil {
			return Sent{}, ErrNoTexts
		}
		// Counted before the destination's limit, so that a source that is
		// refused spends none of it; and whether or not the code is withheld,
		// so that the limit tells nothing.
		if err := s.Texts.Allow(ctx, r.App, r.UserID); err != nil {
			return Sent{}, err
		}
	}
	if err := s.Sends.Allow(ctx, r.App, r.To); err != nil {
		return Sent{}, err
	}
	policy := r.App.CodePolicy()
	c, code := challenge.New(uuid.NewV7(), r.App.ID(), r.UserID, r.Purpose, r.To, s.Clock.Now(), policy)
	err := s.Tx.Tx(ctx, func(ctx context.Context) error {
		if err := s.Challenges.Add(ctx, c); err != nil {
			return err
		}
		if r.Withhold {
			return nil
		}
		return sender.SendCode(ctx, Message{
			AppID: r.App.ID(), AppName: r.App.Name(), To: r.To, Code: code, Lifetime: policy.Lifetime, Purpose: r.Purpose,
		})
	})
	if err != nil {
		return Sent{}, err
	}
	return Sent{ChallengeID: c.ID(), ExpiresAt: c.ExpiresAt()}, nil
}

// NotifyPhoneChanged texts the number that its account left, if ward can
// text. Inside a transaction it is sent only if that commits.
func (s *Service) NotifyPhoneChanged(ctx context.Context, a *app.App, former user.Identifier) error {
	if s.Text == nil {
		return nil
	}
	return s.Text.SendCode(ctx, Message{AppID: a.ID(), AppName: a.Name(), To: former, Purpose: PhoneChanged})
}

// Check spends the challenge that id names on the code. It fails with
// challenge.ErrInvalidCode unless the challenge is the app's, of the purpose,
// and the code right, and then returns the challenge there was, if any. A
// code works once. Call it outside transactions.
func (s *Service) Check(ctx context.Context, a *app.App, id string, purpose challenge.Purpose, code string) (*challenge.Challenge, error) {
	challengeID, err := uuid.Parse(id)
	if err != nil {
		return nil, challenge.ErrInvalidCode
	}
	found, err := s.Challenges.Find(ctx, a.ID(), challengeID)
	if err != nil {
		return nil, err
	}
	// Right or wrong, an entry counts against what the code was sent to.
	if err := s.Guesses.Allow(ctx, a, found.To()); err != nil {
		return nil, err
	}
	used, err := s.Challenges.Use(ctx, a.ID(), challengeID, func(c *challenge.Challenge) error {
		if c.Purpose() != purpose {
			return challenge.ErrInvalidCode
		}
		return c.Try(code, s.Clock.Now(), a.CodePolicy())
	})
	if errors.Is(err, challenge.ErrInvalidCode) {
		return found, err
	}
	return used, err
}
