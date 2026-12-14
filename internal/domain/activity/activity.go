// Package activity records what happens to users' accounts, and from where,
// for the users and the operator to look back on.
package activity

import (
	"context"
	"strings"
	"time"
	"unicode/utf8"
	"uuid"
)

// Client is what a request tells about who sent it. Both are as reported,
// by a browser or an app's backend, and either may be empty.
type Client struct {
	IP        string
	UserAgent string
}

// maxUserAgent bounds the bytes kept of a User-Agent.
const maxUserAgent = 256

// NewClient trims a reported User-Agent to printable text of a bounded
// length.
func NewClient(ip, userAgent string) Client {
	userAgent = strings.Map(func(r rune) rune {
		if r < ' ' || r == 0x7f || r == utf8.RuneError {
			return -1
		}
		return r
	}, strings.ToValidUTF8(userAgent, ""))
	if len(userAgent) > maxUserAgent {
		cut := maxUserAgent
		for !utf8.RuneStart(userAgent[cut]) {
			cut--
		}
		userAgent = userAgent[:cut]
	}
	return Client{IP: ip, UserAgent: strings.TrimSpace(userAgent)}
}

type clientKey struct{}

// WithClient returns a context of a request from c.
func WithClient(ctx context.Context, c Client) context.Context {
	return context.WithValue(ctx, clientKey{}, c)
}

// ClientFrom returns the client of the request of ctx, or the zero Client.
func ClientFrom(ctx context.Context) Client {
	c, _ := ctx.Value(clientKey{}).(Client)
	return c
}

// Kind says what happened.
type Kind string

const (
	Registered           Kind = "registered"
	EmailVerified        Kind = "email_verified"
	SignedIn             Kind = "signed_in"
	SignInFailed         Kind = "sign_in_failed"
	SignedOut            Kind = "signed_out"
	TokenReused          Kind = "token_reused"
	PasswordRejected     Kind = "password_rejected"
	PasswordChanged      Kind = "password_changed"
	PasswordReset        Kind = "password_reset"
	EmailChangeRequested Kind = "email_change_requested"
	EmailChanged         Kind = "email_changed"
	SessionRevoked       Kind = "session_revoked"
	SessionsRevoked      Kind = "sessions_revoked"
	Disabled             Kind = "disabled"
	Enabled              Kind = "enabled"
)

// Event is one thing that happened to a user's account. It goes when the
// user does.
type Event struct {
	ID     uuid.UUID
	UserID uuid.UUID
	Kind   Kind
	At     time.Time
	Client Client
}

// NewEvent records that kind happened to the user in the request of ctx.
func NewEvent(ctx context.Context, userID uuid.UUID, kind Kind, at time.Time) *Event {
	return &Event{ID: uuid.NewV7(), UserID: userID, Kind: kind, At: at, Client: ClientFrom(ctx)}
}

// Page selects some of a user's events, newest first.
type Page struct {
	// Before is the last event of the previous page, or zero.
	Before uuid.UUID
	Limit  int
}

// Repository stores events.
type Repository interface {
	// Add stores the event, in the transaction of ctx if there is one, so
	// that it is kept only if what it records is.
	Add(ctx context.Context, e *Event) error
	ListOfUser(ctx context.Context, userID uuid.UUID, page Page) ([]*Event, error)
	// DeleteBefore forgets the events older than t and returns how many
	// there were.
	DeleteBefore(ctx context.Context, t time.Time) (int64, error)
}

// The bounds of a page of events.
const (
	defaultPageSize = 50
	maxPageSize     = 200
)

// List returns a page of the user's events, and the Before of the next one,
// which is zero on the last. size is 50 when zero and never more than 200.
func List(ctx context.Context, r Repository, userID, before uuid.UUID, size int) ([]*Event, uuid.UUID, error) {
	if size <= 0 {
		size = defaultPageSize
	}
	size = min(size, maxPageSize)
	// One more than asked for tells whether there is a next page.
	events, err := r.ListOfUser(ctx, userID, Page{Before: before, Limit: size + 1})
	if err != nil {
		return nil, uuid.UUID{}, err
	}
	if len(events) <= size {
		return events, uuid.UUID{}, nil
	}
	return events[:size], events[size-1].ID, nil
}
