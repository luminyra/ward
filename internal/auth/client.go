package auth

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/luminyra/cask"
	"github.com/luminyra/coll"
	"github.com/luminyra/seal"
	"github.com/luminyra/ward/internal/secret"
	"github.com/luminyra/ward/internal/store"
)

var (
	ErrInvalidClient = errors.New("ward: invalid OAuth client credentials")
	ErrInvalidScope  = errors.New("ward: OAuth scopes exceed the client's grant")
)

type ClientToken struct {
	AccessToken string `json:"access_token"`
	TokenType   string `json:"token_type"`
	ExpiresIn   int32  `json:"expires_in"`
	Scope       string `json:"scope"`
}

// ClientCredentials authenticates a service account and issues a scoped token.
func (s *Service) ClientCredentials(ctx context.Context, clientID, clientSecret string, requested []string) (ClientToken, error) {
	now := s.now()
	var result ClientToken
	err := s.store.DB.TxWith(ctx, sql.TxOptions{Isolation: sql.LevelRepeatableRead}, func(ctx context.Context) error {
		client, err := s.store.ClientByID(ctx, clientID)
		if errors.Is(err, cask.ErrNotFound) {
			return ErrInvalidClient
		}
		if err != nil {
			return err
		}
		if !matchesClient(client, clientSecret, now) || !client.Active {
			return ErrInvalidClient
		}
		granted, err := s.store.ClientScopes(ctx, client.ID)
		if err != nil {
			return err
		}
		scopes := coll.Uniq(granted)
		if len(requested) != 0 {
			if len(coll.Difference(requested, granted)) != 0 {
				return ErrInvalidScope
			}
			scopes = coll.Uniq(requested)
		}
		if len(scopes) > maxTokenScopes {
			return ErrInvalidScope
		}
		slices.Sort(scopes)
		if client.LastUsedAt == nil || !now.Before(client.LastUsedAt.Add(time.Minute)) {
			if err := s.store.MarkClientUsed(ctx, client.ID, now); err != nil {
				return err
			}
		}
		access, err := s.sign(ctx, seal.Token{
			Subject: client.ID.String(), Tenant: client.TenantID.String(), Audience: s.config.Audience, Scopes: scopes,
			Extra: map[string]any{"kind": "service", "client_id": clientID},
		})
		if err != nil {
			return err
		}
		result = ClientToken{
			AccessToken: access, TokenType: "Bearer", ExpiresIn: int32(s.config.AccessTTL / time.Second), Scope: strings.Join(scopes, " "),
		}
		return nil
	})
	if err != nil && !errors.Is(err, ErrInvalidClient) && !errors.Is(err, ErrInvalidScope) {
		err = errOperation
	}
	if err != nil {
		return ClientToken{}, err
	}
	return result, nil
}

func matchesClient(client store.ClientCredential, value string, now time.Time) bool {
	if secret.Matches(value, client.SecretHash) {
		return true
	}
	return client.PreviousExpiresAt != nil && now.Before(*client.PreviousExpiresAt) && secret.Matches(value, client.PreviousSecretHash)
}
