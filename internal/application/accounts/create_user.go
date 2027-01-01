package accounts

import (
	"context"
	"uuid"

	"github.com/luminyra/veto"
	"github.com/luminyra/ward/internal/domain/activity"
	"github.com/luminyra/ward/internal/domain/user"
)

// CreateUser stores User in its app's pool, as Operator.Create says.
type CreateUser struct{ User NewUser }

type createUser struct{ o *Operator }

func (h createUser) Handle(ctx context.Context, c CreateUser) (*user.User, error) {
	o, n := h.o, c.User
	now := o.Clock.Now()
	claims, claimsErr := n.claims(now)
	var hashErr error
	switch {
	case n.PasswordHash == "" && n.Email == "" && n.Phone == "" && n.Username != "" && len(n.Identities) == 0:
		// With nowhere to reset it by or to send a code to, or a provider to
		// sign in with, such a user could never sign in.
		hashErr = veto.Field("password_hash", n.PasswordHash, veto.Required)
	case n.PasswordHash != "":
		hashErr = veto.Field("password_hash", n.PasswordHash, veto.NewRule("UNSUPPORTED_HASH",
			"must be an Argon2id hash with m up to 131072 and t and p up to 16, or a bcrypt hash of cost 4 to 14", o.Hashes.Supported))
	}
	picture, pictureErr := user.ParsePicture(n.Picture)
	if err := veto.All(claimsErr, hashErr, pictureErr); err != nil {
		return nil, err
	}
	a, err := o.Apps.Get(ctx, n.AppID)
	if err != nil {
		return nil, err
	}
	u, err := user.Import(uuid.NewV7(), a.PoolID(), claims, n.DisplayName, n.PasswordHash, now)
	if err != nil {
		return nil, err
	}
	u.SetPicture(picture)
	if n.Temporary {
		u.MakePasswordTemporary()
	}
	linked, err := n.identities(a, u.ID())
	if err != nil {
		return nil, err
	}
	if err := user.GiveUsername(ctx, o.Users, u, a.UsernamePolicy()); err != nil {
		return nil, err
	}
	if err := o.Users.Add(ctx, u); err != nil {
		return nil, err
	}
	if err := o.record(ctx, u.ID(), activity.Created); err != nil {
		return nil, err
	}
	for _, i := range linked {
		if _, err := o.link(ctx, i); err != nil {
			return nil, err
		}
	}
	return u, nil
}
