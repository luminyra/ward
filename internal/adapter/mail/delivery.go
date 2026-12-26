package mail

import (
	"context"
	"log/slog"
	"time"

	"github.com/luminyra/dove"
	"github.com/luminyra/ward/internal/application/accounts"
	"github.com/luminyra/ward/pkg/clock"
)

// The headers of a staged mail, which say what it is without its content.
const (
	headerApp      = "ward-app"
	headerTemplate = "ward-template"
	headerKind     = "ward-kind"
	// headerExpire is when the mail's link or code stops working, in RFC
	// 3339. A mail without either has none.
	headerExpire = "ward-expire"
)

// kind says what a mail holds.
type kind string

const (
	linkKind   kind = "link"
	codeKind   kind = "code"
	noticeKind kind = "notice"
)

// headers describes m, staged now.
func headers(m accounts.Mail, now time.Time) map[string]string {
	h := map[string]string{headerApp: m.AppID.String(), headerTemplate: string(m.Template), headerKind: string(noticeKind)}
	lifetime := time.Duration(0)
	switch {
	case m.Link != "":
		h[headerKind], lifetime = string(linkKind), m.LinkLifetime
	case m.Code != "":
		h[headerKind], lifetime = string(codeKind), m.CodeLifetime
	default:
		return h
	}
	h[headerExpire] = now.Add(lifetime).UTC().Format(time.RFC3339Nano)
	return h
}

// expireTime returns when the link or code of msg stops working, or false
// for a mail that says no such time.
func expireTime(msg dove.Message) (time.Time, bool) {
	at, err := time.Parse(time.RFC3339Nano, msg.Headers[headerExpire])
	return at, err == nil
}

// Unexpired returns next without the mail whose link or code no longer
// works, as after a long outage of the mail server: it is logged, without
// its recipient or content, and done with.
func Unexpired(next dove.Publisher, clk clock.Clock, logger *slog.Logger) dove.Publisher {
	return unexpired{next, clk, logger}
}

type unexpired struct {
	next   dove.Publisher
	clock  clock.Clock
	logger *slog.Logger
}

func (u unexpired) Publish(ctx context.Context, msgs ...dove.Message) error {
	for _, msg := range msgs {
		if at, ok := expireTime(msg); ok && !u.clock.Now().Before(at) {
			u.logger.WarnContext(ctx, "mail dropped: its link or code expired before it could be sent",
				slog.String("message_id", msg.ID), slog.String("template", msg.Headers[headerTemplate]), slog.Time("expired", at))
			continue
		}
		if err := u.next.Publish(ctx, msg); err != nil {
			return err
		}
	}
	return nil
}
