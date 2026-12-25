package leavers

import (
	"errors"
	"fmt"
	"slices"
	"strings"
)

// ErrUsage marks a mistake in the arguments or in a [Sweep], for which a
// command ends with 2.
var ErrUsage = errors.New("usage")

// Args reads the arguments after the command's name: the app, then any IDs,
// then flags, from the first argument that starts with a hyphen. It takes
// -yes or --yes out of the flags and returns the others for the service's own
// parser, which must refuse arguments that belong to no flag: an ID among the
// flags would otherwise be lost, and without IDs all are looked at.
func Args(args []string) (app string, ids []string, yes bool, flags []string, err error) {
	at := slices.IndexFunc(args, func(a string) bool { return strings.HasPrefix(a, "-") })
	if at < 0 {
		at = len(args)
	}
	for _, a := range args[at:] {
		if a == "-yes" || a == "--yes" {
			yes = true
			continue
		}
		flags = append(flags, a)
	}
	if at == 0 || slices.Contains(args[:at], "") {
		return "", nil, false, flags, fmt.Errorf("%w: name an app, then any IDs, then flags: APP [ID...] [-yes] [flags]", ErrUsage)
	}
	return args[0], args[1:at:at], yes, flags, nil
}
