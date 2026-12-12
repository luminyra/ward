package bootstrap

import (
	"database/sql"
	"log/slog"
	"time"

	"github.com/luminyra/cask"
	"github.com/luminyra/dove/outbox"
	"github.com/luminyra/ioc"
	"github.com/luminyra/ward/internal/adapter/mail"
)

func registerMail(c *ioc.Container) {
	c.Provide(func(c *ioc.Container) (*outbox.Outbox, error) {
		d := &deps{c: c}
		pool := need[*sql.DB](d)
		if d.err != nil {
			return nil, d.err
		}
		return outbox.New(pool, outbox.Config{Dialect: outbox.Postgres})
	})
	c.Provide(func(c *ioc.Container) (*mail.Outbox, error) {
		d := &deps{c: c}
		db := need[*cask.DB](d)
		box := need[*outbox.Outbox](d)
		if d.err != nil {
			return nil, d.err
		}
		return mail.NewOutbox(db, box), nil
	})
	c.Provide(func(c *ioc.Container) (*mail.SMTP, error) {
		d := &deps{c: c}
		cfg := need[Config](d)
		logger := need[*slog.Logger](d)
		if d.err != nil {
			return nil, d.err
		}
		return mail.NewSMTP(mail.SMTPConfig{
			Addr: cfg.SMTPAddr, Username: cfg.SMTPUsername, Password: cfg.SMTPPassword,
			From: cfg.SMTPFrom, Security: mail.Security(cfg.SMTPSecurity),
		}, logger)
	})
	// The relay sends committed mail. Sent rows are kept briefly: they
	// hold links with live tokens.
	c.Provide(func(c *ioc.Container) (*outbox.Relay, error) {
		d := &deps{c: c}
		box := need[*outbox.Outbox](d)
		smtp := need[*mail.SMTP](d)
		logger := need[*slog.Logger](d)
		if d.err != nil {
			return nil, d.err
		}
		return box.Relay(smtp, outbox.RelayConfig{Interval: time.Second, Retention: time.Hour, Logger: logger}), nil
	})
}
