// Package event is the former home of ward's event types, kept so that code
// importing it still builds.
//
// Deprecated: import github.com/luminyra/ward/event, a module of its own
// that needs nothing but the standard library. The names here are aliases
// of its names.
package event

import "github.com/luminyra/ward/event"

// Type is event.Type.
type Type = event.Type

// The types of event.
const (
	UserCreated              = event.UserCreated
	UserUpdated              = event.UserUpdated
	UserDeleted              = event.UserDeleted
	SessionEnded             = event.SessionEnded
	SessionPushTokensChanged = event.SessionPushTokensChanged
	MachineCreated           = event.MachineCreated
	MachineUpdated           = event.MachineUpdated
	MachineDeleted           = event.MachineDeleted
)

// Message is event.Message.
type Message[D any] = event.Message[D]

// The data of the types.
type (
	UserData       = event.UserData
	User           = event.User
	SessionData    = event.SessionData
	PushTokensData = event.PushTokensData
	Device         = event.Device
	MachineData    = event.MachineData
	Machine        = event.Machine
	Reason         = event.Reason
)

// The reasons a session ends.
const (
	ReasonLogout           = event.ReasonLogout
	ReasonRevoked          = event.ReasonRevoked
	ReasonReplaced         = event.ReasonReplaced
	ReasonSessionLimit     = event.ReasonSessionLimit
	ReasonPasswordChanged  = event.ReasonPasswordChanged
	ReasonPasswordReset    = event.ReasonPasswordReset
	ReasonPasswordRemoved  = event.ReasonPasswordRemoved
	ReasonTwoFactorEnabled = event.ReasonTwoFactorEnabled
	ReasonUserDisabled     = event.ReasonUserDisabled
	ReasonUserDeleted      = event.ReasonUserDeleted
	ReasonTokenReused      = event.ReasonTokenReused
	ReasonExpired          = event.ReasonExpired
)
