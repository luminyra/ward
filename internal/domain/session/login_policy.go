package session

import (
	"cmp"
	"slices"

	"github.com/luminyra/veto"
)

// Conflict says what a sign-in does on a platform where the user already
// has open sessions.
type Conflict string

const (
	// Allow keeps the other sessions open.
	Allow Conflict = "allow"
	// Replace ends the other sessions of the platform.
	Replace Conflict = "replace"
	// Reject refuses the sign-in with ErrSignInRejected.
	Reject Conflict = "reject"
)

// Conflicts lists every Conflict.
var Conflicts = []Conflict{Allow, Replace, Reject}

// PlatformRule is the Conflict of one platform.
type PlatformRule struct {
	Platform Platform
	Conflict Conflict
}

// LoginPolicy is an app's rule for what a new sign-in does to the user's
// open sessions. The zero LoginPolicy allows any number of sessions on
// any platform.
type LoginPolicy struct {
	// Rules holds a rule for each platform that has one, in the order of
	// Platforms. Platforms without one allow.
	Rules []PlatformRule
	// MaxSessions is at most how many sessions a user may have open, or zero
	// for no limit.
	MaxSessions int
}

// MaxSessionsLimit bounds LoginPolicy.MaxSessions.
const MaxSessionsLimit = 1000

// Validate reports unknown platforms and conflicts, a platform with more
// than one rule and a negative or excessive MaxSessions. Its violations name
// the fields as requests do.
func (p LoginPolicy) Validate() error {
	seen := map[Platform]bool{}
	unique := veto.NewRule("DUPLICATE_PLATFORM", "has another rule", func(platform Platform) bool {
		duplicate := seen[platform]
		seen[platform] = true
		return !duplicate
	})
	return veto.All(
		veto.Each("platform_rules", p.Rules, func(r PlatformRule) error {
			return veto.All(
				veto.Field("platform", r.Platform, veto.OneOf(Platforms...), unique),
				veto.Field("conflict", r.Conflict, veto.OneOf(Conflicts...)),
			)
		}),
		veto.Field("max_sessions", p.MaxSessions, veto.Between(0, MaxSessionsLimit)),
	)
}

// Normalized returns the policy with its rules in the order of Platforms.
func (p LoginPolicy) Normalized() LoginPolicy {
	rules := slices.Clone(p.Rules)
	slices.SortFunc(rules, func(a, b PlatformRule) int {
		return cmp.Compare(slices.Index(Platforms, a.Platform), slices.Index(Platforms, b.Platform))
	})
	return LoginPolicy{Rules: rules, MaxSessions: p.MaxSessions}
}

// ConflictOf returns the rule of the platform, Allow for one without, and
// for the zero Platform.
func (p LoginPolicy) ConflictOf(platform Platform) Conflict {
	for _, r := range p.Rules {
		if r.Platform == platform && platform != "" {
			return r.Conflict
		}
	}
	return Allow
}

// Ending is an open session that a sign-in ends, and why.
type Ending struct {
	Session *Session
	Reason  EndReason
}

// Admit decides what a sign-in on the device does to the user's open
// sessions, and returns those it ends, or fails with ErrSignInRejected.
//
// Whatever the policy, the sessions of the same device ID end as Replaced:
// the device is signing in again. Then, if the device names a platform,
// its rule applies to the other sessions of that platform: Replace ends
// them as Replaced, and Reject refuses the sign-in if there are any.
// Sessions of no platform, and sign-ins that name none, have no platform
// rule. Last, if the sessions left and the new one exceed MaxSessions, the
// least recently used end as SessionLimit.
func (p LoginPolicy) Admit(open []*Session, d Device) ([]Ending, error) {
	var endings []Ending
	var kept []*Session
	for _, s := range open {
		if d.ID != "" && s.Device().ID == d.ID {
			endings = append(endings, Ending{s, Replaced})
		} else {
			kept = append(kept, s)
		}
	}
	conflict := p.ConflictOf(d.Platform)
	if conflict != Allow {
		rest := kept[:0:0]
		for _, s := range kept {
			switch {
			case s.Device().Platform != d.Platform:
				rest = append(rest, s)
			case conflict == Reject:
				return nil, ErrSignInRejected
			default:
				endings = append(endings, Ending{s, Replaced})
			}
		}
		kept = rest
	}
	if over := len(kept) + 1 - p.MaxSessions; p.MaxSessions > 0 && over > 0 {
		slices.SortStableFunc(kept, func(a, b *Session) int { return a.LastUsedAt().Compare(b.LastUsedAt()) })
		for _, s := range kept[:over] {
			endings = append(endings, Ending{s, SessionLimit})
		}
	}
	return endings, nil
}
