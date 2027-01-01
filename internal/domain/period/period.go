// Package period holds the rule of the durations that operators set.
package period

import (
	"time"

	"github.com/luminyra/veto"
)

// WholeMinutes accepts durations without a rest of seconds, which is how the
// console and the emails say them.
var WholeMinutes = veto.NewRule("WHOLE_MINUTES", "must be whole minutes", func(d time.Duration) bool {
	return d%time.Minute == 0
})
