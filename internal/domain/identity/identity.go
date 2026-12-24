// Package identity links accounts to the OpenID Providers, and WeChat, that
// users sign in with, and keeps the sign-ins with them that are under way.
package identity

import (
	"context"
	"errors"
	"maps"
	"strings"
	"time"
	"uuid"
)

// MaxPerUser is how many identities an account may be linked to.
const MaxPerUser = 10

var (
	// ErrNotFound reports that no identity matches.
	ErrNotFound = errors.New("identity: not found")
	// ErrTaken reports that another account of the pool is linked to the
	// provider's subject.
	ErrTaken = errors.New("identity: linked to another account")
	// ErrTooMany reports an account linked to MaxPerUser identities.
	ErrTooMany = errors.New("identity: too many identities")
)

// External is who a provider says signed in.
type External struct {
	// Provider is the provider's ID in the app, Issuer its issuer and
	// Subject its name for the person, which never changes.
	Provider, Issuer, Subject string
	// Email may be empty, or unverified by the provider.
	Email         string
	EmailVerified bool
	// Name is what the person goes by, if the provider says.
	Name string
	// Picture is the URL of the person's picture, if the provider says and
	// the app takes it.
	Picture string `json:",omitempty"`
	// WeChat is who WeChat says signed in, for a provider of that kind.
	WeChat *WeChat `json:",omitempty"`
}

// WeChat is a WeChat user as one of WeChat's apps knows them.
type WeChat struct {
	// AppID is the WeChat app's, and OpenID the user's name in that app
	// alone.
	AppID, OpenID string
	// UnionID is the user's name in every app of a WeChat Open Platform
	// account, or empty where WeChat does not say.
	UnionID string `json:",omitempty"`
}

// WeChatSubject is the subject that ward keeps a WeChat user by: their
// unionid, so that every app of an Open Platform account signs in to one
// account, or, where WeChat gives none, their openid in the app.
func WeChatSubject(appID, openID, unionID string) string {
	if unionID != "" {
		return "unionid:" + unionID
	}
	return "openid:" + appID + ":" + openID
}

// NewWeChat is whom a WeChat provider says signed in.
func NewWeChat(provider, issuer string, w WeChat, name string) External {
	return External{
		Provider: provider, Issuer: issuer, Subject: WeChatSubject(w.AppID, w.OpenID, w.UnionID), Name: name, WeChat: &w,
	}
}

// Identity is a subject of a provider that signs in to an account. No two
// accounts of a pool share one.
type Identity struct {
	ID, UserID, PoolID uuid.UUID
	// Provider, Email: what the identity was linked as, to tell it apart.
	Provider, Issuer, Subject, Email string
	// OpenIDs are, for a WeChat user, their openid in each WeChat app they
	// signed in with, by AppID, which WeChat Pay asks for. No two identities
	// of a pool have the same openid of an app.
	OpenIDs   map[string]string
	CreatedAt time.Time
}

// New links the subject to the account.
func New(userID, poolID uuid.UUID, e External, now time.Time) *Identity {
	i := &Identity{
		ID: uuid.NewV7(), UserID: userID, PoolID: poolID, CreatedAt: now,
		Provider: e.Provider, Issuer: e.Issuer, Subject: e.Subject, Email: e.Email,
	}
	if e.WeChat != nil {
		i.OpenIDs = map[string]string{e.WeChat.AppID: e.WeChat.OpenID}
	}
	return i
}

// UnionID is the WeChat unionid that the identity is kept by, or "".
func (i *Identity) UnionID() string {
	union, _ := strings.CutPrefix(i.Subject, "unionid:")
	if union == i.Subject {
		return ""
	}
	return union
}

// Repository stores identities.
type Repository interface {
	// Add stores the identity, or returns ErrTaken.
	Add(ctx context.Context, i *Identity) error
	// Find returns the pool's identity of the subject, or ErrNotFound.
	Find(ctx context.Context, poolID uuid.UUID, issuer, subject string) (*Identity, error)
	// FindByOpenID returns the pool's identity that has the openid of the
	// WeChat app, or ErrNotFound.
	FindByOpenID(ctx context.Context, poolID uuid.UUID, appID, openID string) (*Identity, error)
	// SetOpenID records the openid of the WeChat app of the identity,
	// replacing the one it had. It returns ErrTaken if another identity of
	// the pool has it.
	SetOpenID(ctx context.Context, i *Identity, appID, openID string) error
	// SetSubject changes the subject the identity is kept by, as when WeChat
	// first gives the unionid of one kept by an openid. It returns ErrTaken
	// if another identity of the pool has it.
	SetSubject(ctx context.Context, i *Identity, subject string) error
	// OfUser lists the account's identities, oldest first.
	OfUser(ctx context.Context, userID uuid.UUID) ([]*Identity, error)
	// Delete removes the account's identity, or returns ErrNotFound.
	Delete(ctx context.Context, userID, id uuid.UUID) error
	// DeleteAllOfUser removes them all and returns how many there were.
	DeleteAllOfUser(ctx context.Context, userID uuid.UUID) (int64, error)
}

// Find returns the pool's identity of whom a provider says signed in, or
// ErrNotFound. A WeChat user is also found by their openid in the app, as
// kept before WeChat gave their unionid, or after it stopped giving it.
func Find(ctx context.Context, r Repository, poolID uuid.UUID, e External) (*Identity, error) {
	found, err := r.Find(ctx, poolID, e.Issuer, e.Subject)
	if !errors.Is(err, ErrNotFound) || e.WeChat == nil {
		return found, err
	}
	w := e.WeChat
	if w.UnionID != "" {
		found, err = r.Find(ctx, poolID, e.Issuer, WeChatSubject(w.AppID, w.OpenID, ""))
		if !errors.Is(err, ErrNotFound) {
			return found, err
		}
	}
	found, err = r.FindByOpenID(ctx, poolID, w.AppID, w.OpenID)
	// One kept by its unionid is that person's only; another unionid is
	// another person, and WeChat would not change it.
	if err == nil && w.UnionID != "" && found.UnionID() != "" && found.UnionID() != w.UnionID {
		return nil, ErrTaken
	}
	return found, err
}

// Remember records on the identity that whom a provider says signed in was
// found by what WeChat said of them: their unionid, if it was kept by an
// openid, and their openid in the WeChat app.
func Remember(ctx context.Context, r Repository, i *Identity, e External) error {
	if e.WeChat == nil {
		return nil
	}
	if e.WeChat.UnionID != "" && i.UnionID() == "" {
		if err := r.SetSubject(ctx, i, e.Subject); err != nil {
			return err
		}
		i.Subject = e.Subject
	}
	if i.OpenIDs[e.WeChat.AppID] == e.WeChat.OpenID {
		return nil
	}
	if err := r.SetOpenID(ctx, i, e.WeChat.AppID, e.WeChat.OpenID); err != nil {
		return err
	}
	openIDs := maps.Clone(i.OpenIDs)
	if openIDs == nil {
		openIDs = map[string]string{}
	}
	openIDs[e.WeChat.AppID] = e.WeChat.OpenID
	i.OpenIDs = openIDs
	return nil
}
