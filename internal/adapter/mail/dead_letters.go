package mail

import (
	"context"
	"log/slog"

	"github.com/luminyra/dove"
)

// DeadLetters returns the outbox relay's dead-letter publisher for mail.
// It logs each mail the relay gives up on, at Error with the relay's
// headers, and keeps nothing else: the mail's links carry live tokens, so
// a dead letter must not stay in the outbox table or travel further.
func DeadLetters(logger *slog.Logger) dove.Publisher { return deadLetters{logger} }

type deadLetters struct{ logger *slog.Logger }

func (d deadLetters) Publish(ctx context.Context, msgs ...dove.Message) error {
	for _, m := range msgs {
		d.logger.ErrorContext(ctx, "mail not delivered and dropped",
			slog.String("message_id", m.ID), slog.String("topic", m.Headers["dove-original-topic"]),
			slog.String("attempt", m.Headers["dove-attempt"]), slog.String("error", m.Headers["dove-error"]))
	}
	return nil
}
