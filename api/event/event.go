// Package event is what ward's webhooks say: the body that ward posts to an
// app's backend when one of its users changes, a session ends or the push
// tokens of a session change. The sdk module receives them.
package event

import "time"

// Type says what an event tells of. ward may add types, which a receiver
// answers with any 2xx status.
type Type string

// The types of event.
const (
	UserCreated  Type = "user.created"
	UserUpdated  Type = "user.updated"
	UserDeleted  Type = "user.deleted"
	SessionEnded Type = "session.ended"
	// SessionPushTokensChanged tells that an open session has other push
	// tokens than before. The tokens a session takes with it when it ends are
	// told of by SessionEnded alone.
	SessionPushTokensChanged Type = "session.push_tokens_changed"
)

// Message is the body of a webhook, whose Data is that of its Type: UserData
// of the user events, SessionData of session.ended and PushTokensData of
// session.push_tokens_changed.
type Message[D any] struct {
	// ID is the Webhook-Id header, which a retry repeats: use it to drop a
	// message already handled. It is not part of the body.
	ID        string    `json:"-"`
	Type      Type      `json:"type"`
	Timestamp time.Time `json:"timestamp"`
	Data      D         `json:"data"`
}

// UserData is the data of the user events.
type UserData struct {
	AppID string `json:"appId"`
	// User is the user as they are after the change, or were before being
	// deleted, so a receiver need only store or drop it.
	User User `json:"user"`
}

// User is what an app sees of a user.
type User struct {
	UserID        string `json:"userId"`
	Email         string `json:"email"`
	EmailVerified bool   `json:"emailVerified"`
	Username      string `json:"username"`
	Phone         string `json:"phone"`
	PhoneVerified bool   `json:"phoneVerified"`
	DisplayName   string `json:"displayName"`
	Disabled      bool   `json:"disabled"`
}

// SessionData is the data of session.ended.
type SessionData struct {
	AppID  string `json:"appId"`
	UserID string `json:"userId"`
	// SessionID is the sid of the session's access tokens.
	SessionID string    `json:"sessionId"`
	Reason    Reason    `json:"reason"`
	EndTime   time.Time `json:"endTime"`
	Device    Device    `json:"device"`
}

// PushTokensData is the data of session.push_tokens_changed. It holds no
// token: ask UserService.ListPushTargets for those.
type PushTokensData struct {
	AppID  string `json:"appId"`
	UserID string `json:"userId"`
	// SessionID is the sid of the session's access tokens.
	SessionID string `json:"sessionId"`
	// Providers are those the session has a token of since the change, such
	// as apns and fcm, and none when it has no token left.
	Providers []string `json:"providers"`
}

// Device is the device of a session, its fields empty where the client told
// nothing.
type Device struct {
	DeviceID   string `json:"deviceId"`
	Platform   string `json:"platform"`
	Name       string `json:"name"`
	Model      string `json:"model"`
	AppVersion string `json:"appVersion"`
}

// Reason says why a session ended.
type Reason string

// The reasons a session ends.
const (
	// ReasonLogout is a sign-out with the session's refresh token.
	ReasonLogout Reason = "logout"
	// ReasonRevoked is the user ending it, or all their sessions, from a signed-in
	// client.
	ReasonRevoked Reason = "revoked"
	// ReasonReplaced is the device signing in again, or another of its platform
	// under a replace rule.
	ReasonReplaced Reason = "replaced"
	// ReasonSessionLimit is a newer sign-in taking the user over maxSessions.
	ReasonSessionLimit Reason = "session_limit"
	// ReasonPasswordChanged and ReasonPasswordReset are the user changing their password
	// elsewhere, or resetting it.
	ReasonPasswordChanged Reason = "password_changed"
	ReasonPasswordReset   Reason = "password_reset"
	// ReasonPasswordRemoved is a code proving the account's address or number for
	// the first time, which removes a password someone else may have set.
	ReasonPasswordRemoved Reason = "password_removed"
	// ReasonTwoFactorEnabled is the user turning two-factor authentication on
	// elsewhere.
	ReasonTwoFactorEnabled Reason = "two_factor_enabled"
	// ReasonUserDisabled and ReasonUserDeleted are the operator disabling the user, or
	// the account being deleted.
	ReasonUserDisabled Reason = "user_disabled"
	ReasonUserDeleted  Reason = "user_deleted"
	// ReasonTokenReused is a replaced refresh token coming back, so it leaked.
	ReasonTokenReused Reason = "token_reused"
	// ReasonExpired is a session not refreshed in time, or past
	// tokens.session_ttl.
	ReasonExpired Reason = "expired"
)
