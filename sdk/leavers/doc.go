// Package leavers finds the users and machines whom ward deleted without a
// service hearing of it, and has the service delete what it keeps of them: an
// event is lost to a service that was not listening yet, or that was down for
// longer than ward's stream keeps events.
//
// Ward keeps no list of whom it deleted, so [Sweep] goes the other way: it
// asks ward about everyone the service has. Since a wrong answer would delete
// the data of people who are still there, it is careful:
//
//   - The key must be of the app: ward confirms it at /oauth2/revoke. With the
//     key of another app, all users of this one would be unknown to ward.
//   - Only an ID that ward makes is asked about: a UUID in lower case with
//     hyphens for a user, and the same after machine_ for a machine.
//   - Deleted is only whom ward answers 404 about with the reason
//     USER_NOT_FOUND, or MACHINE_NOT_FOUND of a machine, of its own domain.
//     Whatever else it answers leaves the ID unsettled, and untouched.
//   - Somebody of the app must still be there. When ward knows none of those
//     it was asked about, it is more likely the wrong ward than an app whose
//     every user left.
//   - Everything is asked before anything is deleted, and each ID again right
//     before its turn.
//
// A service gives a command of the same form to its operator, who sees first
// what would go:
//
//	SERVICE user delete APP [ID...] [-yes] [flags]
//
// The package uses the standard library alone.
package leavers
