package rpc

import (
	"errors"
	"time"

	"github.com/luminyra/errs"
	"github.com/luminyra/trans"
	"github.com/luminyra/trans/rpc"
	"github.com/luminyra/ward/internal/application/admission"
	"github.com/luminyra/ward/internal/application/codes"
	"github.com/luminyra/ward/internal/application/federation"
	"github.com/luminyra/ward/internal/domain/app"
	"github.com/luminyra/ward/internal/domain/challenge"
	"github.com/luminyra/ward/internal/domain/devicelogin"
	"github.com/luminyra/ward/internal/domain/factor"
	"github.com/luminyra/ward/internal/domain/identity"
	"github.com/luminyra/ward/internal/domain/machine"
	"github.com/luminyra/ward/internal/domain/org"
	"github.com/luminyra/ward/internal/domain/passkey"
	"github.com/luminyra/ward/internal/domain/report"
	"github.com/luminyra/ward/internal/domain/session"
	"github.com/luminyra/ward/internal/domain/user"
	"google.golang.org/genproto/googleapis/rpc/errdetails"
	grpccodes "google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// ErrorDomain qualifies ward's error reasons, here and in the gateway's
// own errors.
const ErrorDomain trans.Domain = "ward.luminyra.dev"

// The public errors ward returns. Messages are fixed strings that never
// include request values.
var (
	errUnknownApp        = ErrorDomain.Error(trans.InvalidArgument, "UNKNOWN_APP", "Unknown app.")
	errCredentials       = ErrorDomain.Error(trans.Unauthenticated, "INVALID_CREDENTIALS", "Invalid credentials.")
	errNotOperator       = ErrorDomain.Error(trans.PermissionDenied, "NOT_AN_OPERATOR", "Only the operator may act for another app.")
	errReadOnlyKey       = ErrorDomain.Error(trans.PermissionDenied, "READ_ONLY_KEY", "This secret key only reads users and their roles.")
	errAppNotFound       = ErrorDomain.Error(trans.NotFound, "APP_NOT_FOUND", "App not found.")
	errSecretNotFound    = ErrorDomain.Error(trans.NotFound, "SECRET_KEY_NOT_FOUND", "Secret key not found.")
	errNoWebhook         = ErrorDomain.Error(trans.NotFound, "WEBHOOK_NOT_FOUND", "Webhook not found.")
	errTooManyHooks      = ErrorDomain.Error(trans.FailedPrecondition, "WEBHOOK_LIMIT", "The app has as many webhooks as it may.")
	errLogin             = ErrorDomain.Error(trans.Unauthenticated, "INVALID_LOGIN", "Wrong account or password.")
	errDisabled          = ErrorDomain.Error(trans.PermissionDenied, "ACCOUNT_DISABLED", "This account is disabled.")
	errClientRequired    = ErrorDomain.Error(trans.Unauthenticated, "CLIENT_AUTHENTICATION_REQUIRED", "Refresh this session with the app's secret key.")
	errRefreshToken      = ErrorDomain.Error(trans.Unauthenticated, "INVALID_REFRESH_TOKEN", "Invalid or expired refresh token.")
	errLinkToken         = ErrorDomain.Error(trans.InvalidArgument, "INVALID_TOKEN", "Invalid or expired link.")
	errAccessToken       = ErrorDomain.Error(trans.Unauthenticated, "INVALID_ACCESS_TOKEN", "Invalid or expired access token.")
	errPassword          = ErrorDomain.Error(trans.InvalidArgument, "INVALID_PASSWORD", "Wrong password.")
	errTemporary         = ErrorDomain.Error(trans.FailedPrecondition, "PASSWORD_CHANGE_REQUIRED", "The password is temporary. Sign in on ward's login page to choose your own.")
	errLastAdmin         = ErrorDomain.Error(trans.FailedPrecondition, "LAST_ADMINISTRATOR", "ward needs an administrator. Give someone else the role first.")
	errConsole           = ErrorDomain.Error(trans.FailedPrecondition, "CONSOLE_APP", "Administrators sign in to this app, so it cannot be deleted.")
	errUserNotFound      = ErrorDomain.Error(trans.NotFound, "USER_NOT_FOUND", "User not found.")
	errEmailTaken        = ErrorDomain.Error(trans.AlreadyExists, "EMAIL_TAKEN", "The address already has an account.")
	errUsernameTaken     = ErrorDomain.Error(trans.AlreadyExists, "USERNAME_TAKEN", "The username is taken.")
	errUsernameReserved  = ErrorDomain.Error(trans.InvalidArgument, "USERNAME_RESERVED", "This username cannot be used. Choose another.")
	errUsernameTooSoon   = ErrorDomain.Error(trans.FailedPrecondition, "USERNAME_CHANGED_RECENTLY", "The username was changed recently. It cannot be changed again yet.")
	errPhoneTaken        = ErrorDomain.Error(trans.AlreadyExists, "PHONE_TAKEN", "The number already has an account.")
	errNoSession         = ErrorDomain.Error(trans.NotFound, "SESSION_NOT_FOUND", "Session not found.")
	errNoEmailChange     = ErrorDomain.Error(trans.FailedPrecondition, "EMAIL_CHANGE_UNAVAILABLE", "This app does not support changing the email address.")
	errNoOrg             = ErrorDomain.Error(trans.NotFound, "ORGANIZATION_NOT_FOUND", "Organization not found.")
	errNotMember         = ErrorDomain.Error(trans.FailedPrecondition, "NOT_A_MEMBER", "The user is not a member of the organization.")
	errNoTemplate        = ErrorDomain.Error(trans.NotFound, "MAIL_TEMPLATE_NOT_FOUND", "No such mail template.")
	errRateLimited       = ErrorDomain.Error(trans.ResourceExhausted, "RATE_LIMITED", "Too many requests. Try again later.")
	errSignedIn          = ErrorDomain.Error(trans.AlreadyExists, "ALREADY_SIGNED_IN", "The account is signed in on another device of this platform.")
	errCode              = ErrorDomain.Error(trans.InvalidArgument, "INVALID_CODE", "Wrong or expired code.")
	errClosed            = ErrorDomain.Error(trans.FailedPrecondition, "SIGN_UP_CLOSED", "Registration is closed.")
	errInviteRequired    = ErrorDomain.Error(trans.FailedPrecondition, "INVITE_REQUIRED", "An invitation code is required.")
	errInviteInvalid     = ErrorDomain.Error(trans.FailedPrecondition, "INVITE_INVALID", "This invitation code cannot be used.")
	errInviteUnavailable = ErrorDomain.Error(trans.Unavailable, "INVITE_UNAVAILABLE", "Invitations are temporarily unavailable.")
	errMethodOff         = ErrorDomain.Error(trans.FailedPrecondition, "SIGN_IN_METHOD_OFF", "This app does not sign in that way.")
	errDeviceLogin       = ErrorDomain.Error(trans.InvalidArgument, "INVALID_DEVICE_LOGIN", "This sign-in request is no longer valid. Start again on the device that wants to sign in.")
	errDeviceNumber      = ErrorDomain.Error(trans.InvalidArgument, "DEVICE_LOGIN_MISMATCH", "That is not the number the other device shows, so the sign-in was refused.")
	errNoTexts           = ErrorDomain.Error(trans.FailedPrecondition, "TEXTS_UNAVAILABLE", "Text messages are not available.")
	errSignInExpired     = ErrorDomain.Error(trans.Unauthenticated, "SIGN_IN_EXPIRED", "The sign-in expired. Sign in again.")
	errNoTwoFactor       = ErrorDomain.Error(trans.FailedPrecondition, "TWO_FACTOR_UNAVAILABLE", "Two-factor authentication is not available.")
	errTwoFactorOn       = ErrorDomain.Error(trans.FailedPrecondition, "TWO_FACTOR_ALREADY_ON", "Two-factor authentication is already on.")
	errTwoFactorOff      = ErrorDomain.Error(trans.FailedPrecondition, "TWO_FACTOR_OFF", "Two-factor authentication is off.")
	errReauthenticate    = ErrorDomain.Error(trans.FailedPrecondition, "REAUTHENTICATION_REQUIRED", "Sign in again to confirm this.")
	errUnverified        = ErrorDomain.Error(trans.FailedPrecondition, "EMAIL_NOT_VERIFIED", "Verify the email address first.")
	errUnverifiedText    = ErrorDomain.Error(trans.FailedPrecondition, "PHONE_NOT_VERIFIED", "Verify the phone number first.")
	errPasskey           = ErrorDomain.Error(trans.InvalidArgument, "INVALID_PASSKEY", "The passkey was not accepted. Try again.")
	errNoPasskey         = ErrorDomain.Error(trans.NotFound, "PASSKEY_NOT_FOUND", "Passkey not found.")
	errPasskeyExists     = ErrorDomain.Error(trans.AlreadyExists, "PASSKEY_EXISTS", "The passkey is registered already.")
	errTooManyKeys       = ErrorDomain.Error(trans.FailedPrecondition, "PASSKEY_LIMIT", "The account has as many passkeys as it may.")
	errNoIdentity        = ErrorDomain.Error(trans.NotFound, "IDENTITY_NOT_FOUND", "Connected account not found.")
	errIdentityTaken     = ErrorDomain.Error(trans.AlreadyExists, "IDENTITY_TAKEN", "That account is already connected to another user.")
	errTooManyLinks      = ErrorDomain.Error(trans.FailedPrecondition, "IDENTITY_LIMIT", "The account has as many connected accounts as it may.")
	errNoProvider        = ErrorDomain.Error(trans.NotFound, "IDENTITY_PROVIDER_NOT_FOUND", "The app does not sign in with this provider.")
	errProviderDown      = ErrorDomain.Error(trans.Unavailable, "IDENTITY_PROVIDER_UNAVAILABLE", "The other sign-in service cannot be reached. Try again later.")
	errProviderRefuse    = ErrorDomain.Error(trans.InvalidArgument, "IDENTITY_REFUSED", "The other sign-in service did not confirm who you are. Try again.")
	errNoMachine         = ErrorDomain.Error(trans.NotFound, "MACHINE_NOT_FOUND", "Machine not found.")
	errNoMachineKey      = ErrorDomain.Error(trans.NotFound, "MACHINE_KEY_NOT_FOUND", "Machine key not found.")
	errMachineKeyDup     = ErrorDomain.Error(trans.AlreadyExists, "MACHINE_KEY_EXISTS", "The machine has this key already.")
	errMachineKeys       = ErrorDomain.Error(trans.FailedPrecondition, "MACHINE_KEY_LIMIT", "The machine has as many keys as it may.")
	errNoReportCase      = ErrorDomain.Error(trans.NotFound, "REPORT_CASE_NOT_FOUND", "Report case not found.")
	errReportSettled     = ErrorDomain.Error(trans.FailedPrecondition, "REPORT_CASE_SETTLED", "These reports were settled in another way already.")
	errEnrollment        = ErrorDomain.Error(trans.InvalidArgument, "INVALID_ENROLLMENT_CODE", "Invalid or expired enrollment code.")
)

// ErrAuthzDisabled is the answer of /v1/authz/ while authz.enabled is off.
// Its reason is authz.ReasonDisabled, by which the authz client knows it.
var ErrAuthzDisabled = ErrorDomain.Error(trans.NotFound, "AUTHZ_DISABLED", "Principal lookups are off here. Set authz.enabled in ward's configuration to serve them.")

// toPublic translates domain errors for mw.MapErrors. Validation errors and unexpected
// failures pass through: trans maps the former to 400 and hides the latter.
func toPublic(err error) error {
	if recent, ok := errors.AsType[*user.UsernameChangedRecentlyError](err); ok {
		return withMetadata(errUsernameTooSoon, map[string]string{"nextUsernameChangeTime": recent.Next.UTC().Format(time.RFC3339)})
	}
	if disabled, ok := errors.AsType[*session.DisabledError](err); ok {
		if disabled.Until.IsZero() {
			return errDisabled
		}
		return withMetadata(errDisabled, map[string]string{"enableTime": disabled.Until.UTC().Format(time.RFC3339)})
	}
	switch {
	case errors.Is(err, app.ErrNotFound):
		return errAppNotFound
	case errors.Is(err, app.ErrSecretKeyNotFound):
		return errSecretNotFound
	case errors.Is(err, app.ErrWebhookNotFound):
		return errNoWebhook
	case errors.Is(err, app.ErrTooManyWebhooks):
		return errTooManyHooks
	case errors.Is(err, session.ErrInvalidCredentials):
		return errLogin
	case errors.Is(err, session.ErrSignInRejected):
		return errSignedIn
	case errors.Is(err, session.ErrClientRequired):
		return errClientRequired
	case errors.Is(err, session.ErrInvalidToken):
		return errRefreshToken
	case errors.Is(err, session.ErrInvalidAccessToken):
		return errAccessToken
	case errors.Is(err, user.ErrInvalidLinkToken):
		return errLinkToken
	case errors.Is(err, user.ErrWrongPassword):
		return errPassword
	case errors.Is(err, user.ErrPasswordTemporary):
		return errTemporary
	case errors.Is(err, user.ErrLastAdmin):
		return errLastAdmin
	case errors.Is(err, app.ErrConsole):
		return errConsole
	case errors.Is(err, user.ErrEmailTaken):
		return errEmailTaken
	case errors.Is(err, user.ErrUsernameTaken):
		return errUsernameTaken
	case errors.Is(err, user.ErrUsernameReserved):
		return errUsernameReserved
	case errors.Is(err, user.ErrPhoneTaken):
		return errPhoneTaken
	case errors.Is(err, org.ErrNotFound):
		return errNoOrg
	case errors.Is(err, org.ErrNotMember):
		return errNotMember
	case errors.Is(err, user.ErrNotFound):
		return errUserNotFound
	case errors.Is(err, session.ErrNotFound):
		return errNoSession
	case errors.Is(err, app.ErrUnknownMailTemplate):
		return errNoTemplate
	case errors.Is(err, app.ErrNoEmailChange):
		return errNoEmailChange
	case errors.Is(err, challenge.ErrInvalidCode), errors.Is(err, factor.ErrInvalidCode):
		return errCode
	case errors.Is(err, factor.ErrNoPending):
		return errSignInExpired
	case errors.Is(err, passkey.ErrInvalid), errors.Is(err, passkey.ErrNoChallenge):
		// The log keeps which check failed.
		return errs.Wrap(errPasskey, err.Error())
	case errors.Is(err, passkey.ErrNotFound):
		return errNoPasskey
	case errors.Is(err, passkey.ErrExists):
		return errPasskeyExists
	case errors.Is(err, passkey.ErrTooMany):
		return errTooManyKeys
	case errors.Is(err, identity.ErrNotFound):
		return errNoIdentity
	case errors.Is(err, identity.ErrTaken):
		return errIdentityTaken
	case errors.Is(err, identity.ErrTooMany):
		return errTooManyLinks
	case errors.Is(err, app.ErrUnknownProvider):
		return errNoProvider
	case errors.Is(err, federation.ErrUnavailable):
		// The log keeps why, such as what the provider answered.
		return errs.Wrap(errProviderDown, err.Error())
	case errors.Is(err, federation.ErrRefused):
		return errs.Wrap(errProviderRefuse, err.Error())
	case errors.Is(err, factor.ErrUnavailable):
		// The log keeps why, such as a key that is gone.
		return errs.Wrap(errNoTwoFactor, err.Error())
	case errors.Is(err, factor.ErrEnrolled):
		return errTwoFactorOn
	case errors.Is(err, factor.ErrNotEnrolled):
		return errTwoFactorOff
	case errors.Is(err, admission.ErrClosed):
		return errClosed
	case errors.Is(err, admission.ErrRequired):
		return errInviteRequired
	case errors.Is(err, admission.ErrInvalid):
		return errInviteInvalid
	case errors.Is(err, admission.ErrUnavailable):
		return errInviteUnavailable
	case errors.Is(err, app.ErrMethodDisabled):
		return errMethodOff
	case errors.Is(err, devicelogin.ErrInvalid):
		return errDeviceLogin
	case errors.Is(err, devicelogin.ErrMismatch):
		return errDeviceNumber
	case errors.Is(err, codes.ErrNoTexts):
		return errNoTexts
	case errors.Is(err, session.ErrReauthenticate):
		return errReauthenticate
	case errors.Is(err, machine.ErrNotFound):
		return errNoMachine
	case errors.Is(err, machine.ErrKeyNotFound):
		return errNoMachineKey
	case errors.Is(err, machine.ErrKeyExists):
		return errMachineKeyDup
	case errors.Is(err, machine.ErrTooManyKeys):
		return errMachineKeys
	case errors.Is(err, machine.ErrInvalidEnrollment):
		return errEnrollment
	case errors.Is(err, report.ErrNotFound):
		return errNoReportCase
	case errors.Is(err, report.ErrSettled):
		return errReportSettled
	case errors.Is(err, user.ErrEmailUnverified):
		return errUnverified
	case errors.Is(err, user.ErrPhoneUnverified):
		return errUnverifiedText
	}
	return err
}

// withMetadata is the public error public with metadata in its ErrorInfo, for
// clients to act on.
func withMetadata(public error, metadata map[string]string) error {
	p := trans.Public(public)
	st, err := status.New(grpccodes.Code(p.Code), p.Message).WithDetails(&errdetails.ErrorInfo{Domain: p.Domain, Reason: p.Reason, Metadata: metadata})
	if err != nil {
		return public
	}
	return rpc.Public(st.Err())
}

// Status returns the HTTP status with which ward answers a call that fails
// with err, for a log that tells a caller's refusal from a failure.
func Status(err error) int { return trans.Public(toPublic(err)).Status }
