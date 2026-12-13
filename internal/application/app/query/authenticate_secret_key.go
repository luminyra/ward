package query

import (
	"context"

	"github.com/luminyra/ward/internal/domain/app"
)

// AuthenticateSecretKeyQuery finds the app that owns an active key.
type AuthenticateSecretKeyQuery struct {
	Secret string
}

// AuthenticateSecretKeyHandler answers AuthenticateSecretKeyQuery.
type AuthenticateSecretKeyHandler struct{ apps ReadModel }

// NewAuthenticateSecretKeyHandler returns a AuthenticateSecretKeyHandler.
func NewAuthenticateSecretKeyHandler(apps ReadModel) *AuthenticateSecretKeyHandler {
	return &AuthenticateSecretKeyHandler{apps: apps}
}

// Handle treats a malformed or revoked key as unknown.
func (h *AuthenticateSecretKeyHandler) Handle(ctx context.Context, q AuthenticateSecretKeyQuery) (*app.App, error) {
	digest, err := app.DigestOf(q.Secret)
	if err != nil {
		return nil, app.ErrNotFound
	}
	return h.apps.AppBySecretKey(ctx, digest)
}
