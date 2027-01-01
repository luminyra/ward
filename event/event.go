// Package event is what ward tells apps' backends: the body of the message
// that ward posts to a webhook, and publishes to NATS, when one of an app's
// users changes, a session ends, the push tokens of a session change, one of
// its machines changes, a user is reported or the app itself is deleted.
//
// It depends on the standard library and github.com/luminyra/dove/envelope
// alone, which itself needs no other module, so that any service can decode
// ward's events. The sdk module receives them.
package event

import (
	"cmp"
	"strings"
	"time"

	"github.com/luminyra/dove/envelope"
)

// Type says what an event tells of. ward may add types, which a receiver
// acknowledges and ignores. Its Matches and MatchesAny read the patterns of a
// webhook subscription's event types: a type itself, a prefix ending in "*",
// such as "session.*", or "*" for every type.
type Type = envelope.Type

// Types lists every type ward sends, in no particular order of importance.
var Types = []Type{UserCreated, UserUpdated, UserDeleted, SessionEnded, SessionPushTokensChanged, MachineCreated, MachineUpdated, MachineDeleted, ReportCreated, ReportSettled, AppDeleted}

// DefaultSubjectPrefix comes before the app and the type in the NATS subject
// of an event, when ward's nats.subject_prefix is not set.
const DefaultSubjectPrefix = "ward.events"

// Subject returns the NATS subject that ward publishes the events of type t
// of app on: prefix, the app and the type, joined by dots, such as
// ward.events.<app>.session.ended. An empty prefix means
// DefaultSubjectPrefix.
func Subject(prefix, app string, t Type) string {
	return envelope.Subject(cmp.Or(prefix, DefaultSubjectPrefix), app, t)
}

// Subjects returns the NATS subject filter of every event of app under
// prefix: ward.events.<app>.> by default. An empty app takes every app's.
func Subjects(prefix, app string) string {
	return envelope.Subjects(cmp.Or(prefix, DefaultSubjectPrefix), app)
}

// Filter returns the NATS subject filter of the events of app whose types
// are those that types names: a type, such as user.deleted, or a pattern in
// the wildcards of NATS, such as user.> or *.deleted. An empty app takes
// every app's: ward.events.*.user.> by default.
func Filter(prefix, app, types string) string {
	return envelope.Filter(cmp.Or(prefix, DefaultSubjectPrefix), app, types)
}

// The headers of an event published to NATS, besides dove's envelope
// (Dove-Id, the event's ID, and Dove-Key, the ID of the user, machine or app) and
// the content type, application/json. Webhooks carry none of them: their body
// says the same.
const (
	// HeaderType holds the event's Type.
	HeaderType = "Ward-Event-Type"
	// HeaderApp holds the ID of the app that it is about, or whose user is.
	HeaderApp = "Ward-App-Id"
)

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
	// MachineCreated, MachineUpdated and MachineDeleted tell of an app's
	// machines, as the user events tell of its users. Disabling or enabling
	// one is an update, of Machine.Disabled.
	MachineCreated Type = "machine.created"
	MachineUpdated Type = "machine.updated"
	MachineDeleted Type = "machine.deleted"
	// ReportCreated tells that one of the app's users reported another, and
	// ReportSettled that the operator closed the case of the reports of a
	// user, once for all of them.
	ReportCreated Type = "report.created"
	ReportSettled Type = "report.settled"
	// AppDeleted tells that an app was deleted, for good, with its sessions,
	// its machines and its users, but for those that other apps share: none of
	// them gets an event of their own. The app's own webhooks went with it, so
	// it comes over NATS and to the webhooks of ward's configuration alone.
	AppDeleted Type = "app.deleted"
)

// Message is the body of an event, whose Data is that of its Type: UserData
// of the user events, SessionData of session.ended, PushTokensData of
// session.push_tokens_changed, MachineData of the machine events, ReportData of
// report.created, ReportSettledData of report.settled and AppData of
// app.deleted.
//
// Its ID is the Webhook-Id header of a webhook, and the Dove-Id header of a
// NATS message. A retry repeats it, and an event sent both ways has the same
// ID on each, so use it to drop an event already handled. It is not part of
// the body.
//
// Every app of a user's pool gets an event of its own of the user, with an ID
// of its own.
type Message[D any] = envelope.Message[D]

// UserData is the data of the user events.
type UserData struct {
	AppID string `json:"appId"`
	// UserID is User.UserID, where every event has the user it is about.
	UserID string `json:"userId"`
	// User is the user as they are after the change, so a receiver need only
	// store it. Of a deleted user it has the UserID alone.
	User User `json:"user"`
}

// User is what an event tells of a user. A field that is empty or false is
// not in the body. A phone number is not told at all: ask ward for it, with
// Users.Get.
type User struct {
	UserID        string `json:"userId"`
	Email         string `json:"email,omitempty"`
	EmailVerified bool   `json:"emailVerified,omitempty"`
	Username      string `json:"username,omitempty"`
	DisplayName   string `json:"displayName,omitempty"`
	// Picture is where the user's picture is: a URL if it starts with
	// https://, and otherwise a key that the app understands.
	Picture  string `json:"picture,omitempty"`
	Disabled bool   `json:"disabled,omitempty"`
	// DisableReason and DisableEndTime are why a disabled user is, as the
	// operator wrote it, and when they are enabled by themselves, if either is
	// known.
	DisableReason  string    `json:"disableReason,omitempty"`
	DisableEndTime time.Time `json:"disableEndTime,omitzero"`
}

// ReportData is the data of report.created.
type ReportData struct {
	AppID string `json:"appId"`
	// UserID is who was reported.
	UserID string `json:"userId"`
	// CaseID names all reports of the user that are open together, and is that
	// of the report.settled that closes them.
	CaseID   string `json:"caseId"`
	ReportID string `json:"reportId"`
	// ReporterID is who reported them.
	ReporterID string `json:"reporterId"`
	// Kind is the app's word for what is wrong, such as spam.
	Kind       string    `json:"kind"`
	CreateTime time.Time `json:"createTime"`
}

// Resolution says how the operator closed the reports of a user.
type Resolution string

// The resolutions: the operator found the reports wrong, or right. Whether
// anything was done to the user, user.updated tells.
const (
	Dismissed Resolution = "dismissed"
	Upheld    Resolution = "upheld"
)

// ReportSettledData is the data of report.settled.
type ReportSettledData struct {
	AppID string `json:"appId"`
	// UserID is who was reported.
	UserID      string     `json:"userId"`
	CaseID      string     `json:"caseId"`
	Resolution  Resolution `json:"resolution"`
	Reason      string     `json:"reason,omitempty"`
	ReportCount int64      `json:"reportCount"`
	SettleTime  time.Time  `json:"settleTime"`
}

// MachineData is the data of the machine events.
type MachineData struct {
	AppID string `json:"appId"`
	// UserID is Machine.MachineID, where every event has whom it is about: a
	// machine acts as a user does.
	UserID string `json:"userId"`
	// Machine is the machine as it is after the change, or was before being
	// deleted.
	Machine Machine `json:"machine"`
}

// Machine is what an app sees of one of its machines: a principal that is
// not a person, such as an AI agent, a bot or an executor.
type Machine struct {
	// MachineID is machine_ and a UUID, the sub of its access tokens.
	MachineID string `json:"machineId"`
	// Kind is the app's word for what it is, such as agent.
	Kind        string `json:"kind"`
	DisplayName string `json:"displayName"`
	// OwnerUserID is the user who owns it, or empty when the app does.
	OwnerUserID string `json:"ownerUserId"`
	// OrganizationID is the organization it acts in, or empty.
	OrganizationID string `json:"organizationId"`
	Disabled       bool   `json:"disabled"`
}

// AppData is the data of app.deleted.
type AppData struct {
	// AppID is the app that is gone. Its ID is never used again.
	AppID string `json:"appId"`
}

// IsMachine reports whether id, the subject of an access token or the ID
// of an event, names a machine rather than a user.
func IsMachine(id string) bool { return strings.HasPrefix(id, MachinePrefix) }

// MachinePrefix starts the ID of every machine. A user's ID is a bare UUID.
const MachinePrefix = "machine_"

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

// ErrMalformed marks a body that is not an event, or whose data does not have
// the form of its type, which no retry can handle: a consumer should drop it.
var ErrMalformed = envelope.ErrMalformed

// TypeOf returns the type of the event in body.
func TypeOf(body []byte) (Type, error) { return envelope.TypeOf(body) }

// Decode decodes body, the event whose ID is id, as a Message of D, the data
// of its type.
func Decode[D any](id string, body []byte) (Message[D], error) {
	return envelope.Decode[D](id, body)
}
