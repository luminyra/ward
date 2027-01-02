package persistence

import (
	"context"
	"crypto/sha256"
	"errors"
	"strings"
	"time"
	"uuid"

	"github.com/luminyra/cask"
	"github.com/luminyra/ward/internal/domain/oauth"
)

type authCodePO struct {
	Digest        []byte    `db:"digest,pk"`
	AppID         uuid.UUID `db:"app_id"`
	UserID        uuid.UUID `db:"user_id"`
	SignOnID      uuid.UUID `db:"sign_on_id"`
	RedirectURI   string    `db:"redirect_uri"`
	CodeChallenge string    `db:"code_challenge"`
	Nonce         string    `db:"nonce"`
	// Scopes is space-separated.
	Scopes    string     `db:"scopes"`
	AuthTime  time.Time  `db:"auth_time"`
	ExpiresAt time.Time  `db:"expires_at"`
	Used      bool       `db:"used"`
	SessionID *uuid.UUID `db:"session_id"`
	// ClientID is null, and Resource empty, for an app's own.
	ClientID *uuid.UUID `db:"client_id"`
	Resource string     `db:"resource"`
	OrgID    *uuid.UUID `db:"organization_id"`
}

func (po authCodePO) toDomain() *oauth.Code {
	c := &oauth.Code{
		Digest: [sha256.Size]byte(po.Digest),
		AppID:  po.AppID, UserID: po.UserID, SignOnID: po.SignOnID, RedirectURI: po.RedirectURI, Challenge: po.CodeChallenge,
		Nonce: po.Nonce, Scopes: strings.Fields(po.Scopes), AuthTime: po.AuthTime,
		ExpiresAt: po.ExpiresAt, Used: po.Used, Resource: po.Resource,
	}
	if po.ClientID != nil {
		c.ClientID = *po.ClientID
	}
	if po.OrgID != nil {
		c.OrganizationID = *po.OrgID
	}
	if po.SessionID != nil {
		c.SessionID = *po.SessionID
	}
	return c
}

// CodeRepository implements oauth.Repository.
type CodeRepository struct {
	db    *cask.DB
	codes *cask.Table[authCodePO]
}

// NewCodeRepository keeps authorization codes in db.
func NewCodeRepository(db *cask.DB) *CodeRepository {
	return &CodeRepository{db: db, codes: db.Table[authCodePO]("auth_codes")}
}

func (r *CodeRepository) Add(ctx context.Context, c *oauth.Code) error {
	return r.codes.Insert(ctx, &authCodePO{
		Digest: c.Digest[:], AppID: c.AppID, UserID: c.UserID, SignOnID: c.SignOnID, RedirectURI: c.RedirectURI,
		CodeChallenge: c.Challenge, Nonce: c.Nonce, Scopes: strings.Join(c.Scopes, " "), AuthTime: c.AuthTime,
		ExpiresAt: c.ExpiresAt, Used: c.Used, ClientID: nullable(c.ClientID), Resource: c.Resource,
		OrgID: nullable(c.OrganizationID),
	})
}

func (r *CodeRepository) Redeem(ctx context.Context, digest [sha256.Size]byte, fn func(*oauth.Code) error) error {
	return r.db.Tx(ctx, func(ctx context.Context) error {
		po, err := r.codes.First(ctx, cask.Args{"digest": digest[:]}, cask.ForUpdate())
		if errors.Is(err, cask.ErrNotFound) {
			return oauth.ErrInvalidGrant
		}
		if err != nil {
			return err
		}
		c := po.toDomain()
		if err := fn(c); err != nil {
			return err
		}
		var sessionID *uuid.UUID
		if c.SessionID != (uuid.UUID{}) {
			sessionID = &c.SessionID
		}
		_, err = r.db.Exec(ctx, `UPDATE auth_codes SET used = @used, session_id = @session WHERE digest = @digest`,
			cask.Args{"used": c.Used, "session": sessionID, "digest": digest[:]})
		return err
	})
}

func (r *CodeRepository) SessionOf(ctx context.Context, digest [sha256.Size]byte) (uuid.UUID, error) {
	po, err := r.codes.First(ctx, cask.Args{"digest": digest[:]})
	if errors.Is(err, cask.ErrNotFound) {
		return uuid.UUID{}, oauth.ErrInvalidGrant
	}
	if err != nil {
		return uuid.UUID{}, err
	}
	return po.toDomain().SessionID, nil
}

// DeleteExpired removes the codes nobody traded in time, and those traded
// long enough ago that a second use matters no more.
func (r *CodeRepository) DeleteExpired(ctx context.Context, now time.Time) (int64, error) {
	res, err := r.db.Exec(ctx, `DELETE FROM auth_codes WHERE expires_at <= @before`, cask.Args{"before": now.Add(-time.Hour)})
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}
