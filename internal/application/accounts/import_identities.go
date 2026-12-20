package accounts

import (
	"context"
	"errors"
	"maps"
	"regexp"
	"slices"
	"uuid"

	"github.com/luminyra/veto"
	"github.com/luminyra/ward/internal/domain/activity"
	"github.com/luminyra/ward/internal/domain/app"
	"github.com/luminyra/ward/internal/domain/identity"
	"github.com/luminyra/ward/internal/domain/user"
)

// ImportedIdentity is a provider's account that a user moved from another
// system signed in with there, for them to sign in with here.
type ImportedIdentity struct {
	// Provider is the ID of one of the app's providers.
	Provider string
	// Subject is the OpenID Provider's sub of the person, for a provider of
	// that kind.
	Subject string
	// UnionID and OpenIDs, by WeChat AppID, are the WeChat user's, for a
	// WeChat provider: a unionid, at least one openid, or both. The openids
	// may be of WeChat apps that the provider does not sign in with, such as
	// a Mini Program's.
	UnionID string
	OpenIDs map[string]string
	// Email is what the provider said of the person, to tell the identity
	// apart; it may be empty.
	Email string
}

// weChatID is what an openid, a unionid or an AppID looks like.
var weChatID = regexp.MustCompile(`^[A-Za-z0-9_-]{1,128}$`)

// maxImportedOpenIDs bounds the WeChat apps an imported identity names.
const maxImportedOpenIDs = 20

// identity is the identity of the import for the user, checked against the
// app's providers.
func (i ImportedIdentity) identity(a *app.App, userID uuid.UUID, field string) (*identity.Identity, error) {
	p, ok := a.Provider(i.Provider)
	if !ok {
		return nil, veto.Field(field+".provider", i.Provider, veto.NewRule("UNKNOWN_PROVIDER",
			"must be the ID of one of the app's providers", func(string) bool { return false }))
	}
	empty := func(s string) bool { return s == "" }
	var errs []error
	errs = append(errs, veto.Field(field+".email", i.Email, veto.MaxRunes(254)))
	if !p.IsWeChat() {
		errs = append(errs,
			veto.Field(field+".subject", i.Subject, veto.Required, veto.MaxRunes(255)),
			veto.Field(field+".union_id", i.UnionID, veto.NewRule("NOT_WECHAT", "must be empty for an OpenID Provider", empty)),
			veto.Field(field+".open_ids", len(i.OpenIDs), veto.NewRule("NOT_WECHAT", "must be empty for an OpenID Provider",
				func(n int) bool { return n == 0 })),
		)
		if err := veto.All(errs...); err != nil {
			return nil, err
		}
		return &identity.Identity{
			ID: uuid.NewV7(), UserID: userID, PoolID: a.PoolID(), Provider: p.ID, Issuer: p.Issuer, Subject: i.Subject, Email: i.Email,
		}, nil
	}
	errs = append(errs,
		veto.Field(field+".subject", i.Subject, veto.NewRule("WECHAT_SUBJECT", "must be empty for a WeChat provider: give union_id or open_ids", empty)),
		veto.Field(field+".union_id", i.UnionID, veto.NewRule("UNION_ID", "must be a unionid", func(s string) bool { return s == "" || weChatID.MatchString(s) })),
		veto.Field(field+".open_ids", len(i.OpenIDs), veto.Max(maxImportedOpenIDs)),
	)
	if i.UnionID == "" && len(i.OpenIDs) == 0 {
		errs = append(errs, veto.Field(field+".union_id", "", veto.NewRule("WECHAT_ID", "a WeChat identity needs a union_id, open_ids or both",
			func(string) bool { return false })))
	}
	apps := slices.Sorted(maps.Keys(i.OpenIDs))
	for _, appID := range apps {
		errs = append(errs, veto.Field(field+".open_ids."+appID, appID+" "+i.OpenIDs[appID], veto.NewRule("OPEN_ID",
			"must map a WeChat AppID to the user's openid in it", func(string) bool {
				return weChatID.MatchString(appID) && weChatID.MatchString(i.OpenIDs[appID])
			})))
	}
	if err := veto.All(errs...); err != nil {
		return nil, err
	}
	subject := identity.WeChatSubject("", "", i.UnionID)
	if i.UnionID == "" {
		subject = identity.WeChatSubject(apps[0], i.OpenIDs[apps[0]], "")
	}
	return &identity.Identity{
		ID: uuid.NewV7(), UserID: userID, PoolID: a.PoolID(), Provider: p.ID, Issuer: p.Issuer, Subject: subject, Email: i.Email,
		OpenIDs: maps.Clone(i.OpenIDs),
	}, nil
}

// ImportIdentity links the app's user, such as one moved from another
// system, to a provider's account that they signed in with there, and mails
// nothing. Importing it again is no error, and adds the openids it did not
// have. It fails with identity.ErrTaken if another account has it or one of
// its openids, with identity.ErrTooMany, and reports invalid fields, an
// unknown provider among them, as a validation error.
func (o *Operator) ImportIdentity(ctx context.Context, appID, userID uuid.UUID, i ImportedIdentity) (*identity.Identity, error) {
	return o.commands().importIdentity.Handle(ctx, ImportIdentity{AppID: appID, UserID: userID, Identity: i})
}

// ImportIdentity links the user UserID of the app AppID's pool to Identity,
// as Operator.ImportIdentity says.
type ImportIdentity struct {
	AppID, UserID uuid.UUID
	Identity      ImportedIdentity
}

type importIdentity struct{ o *Operator }

func (h importIdentity) Handle(ctx context.Context, c ImportIdentity) (*identity.Identity, error) {
	o := h.o
	a, err := o.Apps.Get(ctx, c.AppID)
	if err != nil {
		return nil, err
	}
	linked, err := c.Identity.identity(a, c.UserID, "identity")
	if err != nil {
		return nil, err
	}
	u, err := o.Users.Lock(ctx, c.UserID)
	if err != nil {
		return nil, err
	}
	if u.PoolID() != a.PoolID() {
		return nil, user.ErrNotFound
	}
	return o.link(ctx, linked)
}

// link stores the identity of an import, or adds what it says to the one the
// user has already: found by its subject, or by one of its openids, as one
// kept before its unionid was known. It records a new link.
func (o *Operator) link(ctx context.Context, linked *identity.Identity) (*identity.Identity, error) {
	held, err := o.Identities.Find(ctx, linked.PoolID, linked.Issuer, linked.Subject)
	if errors.Is(err, identity.ErrNotFound) {
		held, err = nil, nil
	}
	if err != nil {
		return nil, err
	}
	for _, appID := range slices.Sorted(maps.Keys(linked.OpenIDs)) {
		other, err := o.Identities.FindByOpenID(ctx, linked.PoolID, appID, linked.OpenIDs[appID])
		switch {
		case errors.Is(err, identity.ErrNotFound):
			continue
		case err != nil:
			return nil, err
		case held == nil && (other.UnionID() == "" || other.Subject == linked.Subject):
			held = other
		case held == nil || other.ID != held.ID:
			return nil, identity.ErrTaken
		}
	}
	switch {
	case held == nil:
		return o.add(ctx, linked)
	case held.UserID != linked.UserID:
		return nil, identity.ErrTaken
	}
	if held.Subject != linked.Subject && linked.UnionID() != "" {
		if err := o.Identities.SetSubject(ctx, held, linked.Subject); err != nil {
			return nil, err
		}
		held.Subject = linked.Subject
	}
	for _, appID := range slices.Sorted(maps.Keys(linked.OpenIDs)) {
		if err := identity.Remember(ctx, o.Identities, held, identity.External{
			Subject: held.Subject, WeChat: &identity.WeChat{AppID: appID, OpenID: linked.OpenIDs[appID]},
		}); err != nil {
			return nil, err
		}
	}
	return held, nil
}

// add stores a new identity of the user's.
func (o *Operator) add(ctx context.Context, linked *identity.Identity) (*identity.Identity, error) {
	have, err := o.Identities.OfUser(ctx, linked.UserID)
	if err != nil {
		return nil, err
	}
	if len(have) >= identity.MaxPerUser {
		return nil, identity.ErrTooMany
	}
	linked.CreatedAt = o.Clock.Now()
	if err := o.Identities.Add(ctx, linked); err != nil {
		return nil, err
	}
	return linked, o.record(ctx, linked.UserID, activity.IdentityLinked)
}

// ListIdentities lists the identities of the app's user, oldest first.
func (o *Operator) ListIdentities(ctx context.Context, appID, userID uuid.UUID) ([]*identity.Identity, error) {
	if _, err := o.Get(ctx, appID, userID); err != nil {
		return nil, err
	}
	return o.Identities.OfUser(ctx, userID)
}
