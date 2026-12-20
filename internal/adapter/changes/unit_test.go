package changes_test

import (
	"time"

	"github.com/luminyra/dove"
	"github.com/luminyra/ward/internal/adapter/webhook"
	"github.com/luminyra/ward/internal/application/usecase"
)

// unitOf is ward's unit of work over tx, staging through publisher the
// messages that webhook.Mapper makes, for the apps that pools finds.
func unitOf(tx usecase.Transactor, publisher dove.Publisher, pools webhook.Pools) *usecase.Unit {
	return usecase.NewUnit(tx, publisher, webhook.Mapper(pools))
}

var now = time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
