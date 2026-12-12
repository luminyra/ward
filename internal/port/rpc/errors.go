package rpc

import (
	"errors"

	"github.com/luminyra/errs"
	"github.com/luminyra/trans"
	"github.com/luminyra/ward/internal/domain/app"
	"github.com/luminyra/ward/internal/domain/session"
	"github.com/luminyra/ward/internal/domain/user"
)

// The public errors ward returns. Messages are fixed strings that never
// include request values.
var (
	errUnknownApp     = public(trans.InvalidArgument, "UNKNOWN_APP", "Unknown app.", "ward: unknown or missing app")
	errCredentials    = public(trans.Unauthenticated, "INVALID_CREDENTIALS", "Invalid credentials.", "ward: invalid bearer credential")
	errAppNotFound    = public(trans.NotFound, "APP_NOT_FOUND", "App not found.", "ward: app not found")
	errSecretNotFound = public(trans.NotFound, "SECRET_KEY_NOT_FOUND", "Secret key not found.", "ward: secret key not found")
	errLogin          = public(trans.Unauthenticated, "INVALID_LOGIN", "Invalid email or password.", "ward: login failed")
	errRefreshToken   = public(trans.Unauthenticated, "INVALID_REFRESH_TOKEN", "Invalid or expired refresh token.", "ward: refresh token rejected")
	errUserToken      = public(trans.InvalidArgument, "INVALID_TOKEN", "Invalid or expired link.", "ward: one-time token rejected")
	errRateLimited    = public(trans.ResourceExhausted, "RATE_LIMITED", "Too many requests. Try again later.", "ward: rate limited")
	// mw.Authorize answers PermissionDenied, rather than Unauthenticated,
	// for an error with this code.
	errForbidden = errs.New("ward: caller lacks the required scope", errs.Code.Attr("SEAL_FORBIDDEN"))
)

func public(code trans.Code, reason, message, diagnostic string) error {
	return errs.New(diagnostic, trans.Status(code), errs.Public.Attr(message), trans.Reason("ward.luminyra.dev", reason))
}

// toPublic translates domain errors. Validation errors and unexpected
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
	case errors.Is(err, user.ErrInvalidToken):
		return errUserToken
	}
	return err
}
