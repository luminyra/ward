package federation

import "errors"

var (
	// ErrUnavailable reports a provider that cannot be reached, or whose
	// discovery document ward cannot use.
	ErrUnavailable = errors.New("federation: the provider is unavailable")
	// ErrRefused reports a provider that would not say who signed in, or
	// whose answer does not check out.
	ErrRefused = errors.New("federation: the provider's answer was not accepted")
)
