package rpc

import (
	"errors"

	"github.com/luminyra/trans"
	"github.com/luminyra/ward/internal/domain/app"
	"github.com/luminyra/ward/internal/domain/session"
	"github.com/luminyra/ward/internal/domain/user"
)

// domain qualifies ward's error reasons.
const domain trans.Domain = "ward.luminyra.dev"

// The public errors ward returns. Messages are fixed strings that never
// include request values.
var (
	errUnknownApp     = domain.Error(trans.InvalidArgument, "UNKNOWN_APP", "Unknown app.")
	errCredentials    = domain.Error(trans.Unauthenticated, "INVALID_CREDENTIALS", "Invalid credentials.")
	errAppNotFound    = domain.Error(trans.NotFound, "APP_NOT_FOUND", "App not found.")
	errSecretNotFound = domain.Error(trans.NotFound, "SECRET_KEY_NOT_FOUND", "Secret key not found.")
	errLogin          = domain.Error(trans.Unauthenticated, "INVALID_LOGIN", "Invalid email or password.")
	errRefreshToken   = domain.Error(trans.Unauthenticated, "INVALID_REFRESH_TOKEN", "Invalid or expired refresh token.")
	errLinkToken      = domain.Error(trans.InvalidArgument, "INVALID_TOKEN", "Invalid or expired link.")
	errRateLimited    = domain.Error(trans.ResourceExhausted, "RATE_LIMITED", "Too many requests. Try again later.")
)

// toPublic translates domain errors for mw.MapErrors. Validation errors and unexpected
// failures pass through: trans maps the former to 400 and hides the latter.
func toPublic(err error) error {
	switch {
	case errors.Is(err, app.ErrNotFound):
		return errAppNotFound
	case errors.Is(err, app.ErrSecretKeyNotFound):
		return errSecretNotFound
	case errors.Is(err, session.ErrInvalidCredentials):
		return errLogin
	case errors.Is(err, session.ErrInvalidToken):
		return errRefreshToken
	case errors.Is(err, user.ErrInvalidLinkToken):
		return errLinkToken
	}
	return err
}
