package mail

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/tls"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"mime"
	"mime/quotedprintable"
	"net"
	"net/mail"
	"net/smtp"
	"net/textproto"
	"strings"
	"time"

	"github.com/luminyra/dove"
)

// Security says how SMTP connections are protected.
type Security string

const (
	// StartTLS upgrades a plain connection, usually on port 587, and fails
	// if the server cannot.
	StartTLS Security = "starttls"
	// ImplicitTLS connects with TLS from the start, usually on port 465.
	ImplicitTLS Security = "tls"
	// Plaintext sends everything in the clear. Use it only with a local
	// relay or a development mail catcher.
	Plaintext Security = "none"
)

// SMTPConfig locates the mail server.
type SMTPConfig struct {
	// Addr is host:port.
	Addr     string
	Username string
	Password string
	// From is the sender address, such as "Ward <no-reply@example.com>".
	From     string
	Security Security
	// Timeout bounds each delivery. Zero selects 30 seconds.
	Timeout time.Duration
	// TLS overrides the TLS settings, for example to trust a test server.
	TLS *tls.Config
}

// SMTP delivers the outbox's mail. It implements dove.Publisher for the
// outbox relay.
type SMTP struct {
	cfg    SMTPConfig
	from   *mail.Address
	host   string
	logger *slog.Logger
}

// NewSMTP checks the configuration without connecting.
func NewSMTP(cfg SMTPConfig, logger *slog.Logger) (*SMTP, error) {
	host, _, err := net.SplitHostPort(cfg.Addr)
	if err != nil {
		return nil, fmt.Errorf("mail: SMTP address: %w", err)
	}
	from, err := mail.ParseAddress(cfg.From)
	if err != nil {
		return nil, fmt.Errorf("mail: sender address: %w", err)
	}
	switch cfg.Security {
	case StartTLS, ImplicitTLS, Plaintext:
	default:
		return nil, fmt.Errorf("mail: unknown SMTP security %q", cfg.Security)
	}
	if cfg.Timeout <= 0 {
		cfg.Timeout = 30 * time.Second
	}
	return &SMTP{cfg: cfg, from: from, host: host, logger: logger}, nil
}

// Publish sends each message in turn. A message the server refuses for
// good, such as an unknown mailbox, is logged and dropped; any other
// failure stops Publish, and the relay tries again later.
func (s *SMTP) Publish(ctx context.Context, msgs ...dove.Message) error {
	for _, msg := range msgs {
		var m message
		if err := json.Unmarshal(msg.Payload, &m); err != nil {
			s.logger.ErrorContext(ctx, "mail dropped: unreadable outbox message", slog.String("id", msg.ID), slog.Any("error", err))
			continue
		}
		err := s.send(ctx, m)
		var reply *textproto.Error
		if errors.As(err, &reply) && reply.Code >= 500 {
			s.logger.WarnContext(ctx, "mail refused by the server", slog.String("id", msg.ID), slog.Int("code", reply.Code))
			continue
		}
		if err != nil {
			return err
		}
	}
	return nil
}

func (s *SMTP) send(ctx context.Context, m message) error {
	to, err := mail.ParseAddress(m.To)
	if err != nil {
		return &textproto.Error{Code: 501, Msg: "invalid recipient"}
	}
	ctx, cancel := context.WithTimeout(ctx, s.cfg.Timeout)
	defer cancel()
	conn, err := (&net.Dialer{}).DialContext(ctx, "tcp", s.cfg.Addr)
	if err != nil {
		return err
	}
	deadline, _ := ctx.Deadline()
	_ = conn.SetDeadline(deadline)
	tlsConfig := s.tlsConfig()
	if s.cfg.Security == ImplicitTLS {
		conn = tls.Client(conn, tlsConfig)
	}
	c, err := smtp.NewClient(conn, s.host)
	if err != nil {
		conn.Close()
		return err
	}
	defer c.Close()
	if s.cfg.Security == StartTLS {
		if ok, _ := c.Extension("STARTTLS"); !ok {
			return errors.New("mail: the SMTP server does not offer STARTTLS")
		}
		if err := c.StartTLS(tlsConfig); err != nil {
			return err
		}
	}
	if s.cfg.Username != "" {
		if err := c.Auth(smtp.PlainAuth("", s.cfg.Username, s.cfg.Password, s.host)); err != nil {
			return err
		}
	}
	if err := c.Mail(s.from.Address); err != nil {
		return err
	}
	if err := c.Rcpt(to.Address); err != nil {
		return err
	}
	w, err := c.Data()
	if err != nil {
		return err
	}
	if _, err := w.Write(s.compose(to, m)); err != nil {
		return err
	}
	if err := w.Close(); err != nil {
		return err
	}
	return c.Quit()
}

func (s *SMTP) tlsConfig() *tls.Config {
	if s.cfg.TLS != nil {
		return s.cfg.TLS
	}
	return &tls.Config{ServerName: s.host, MinVersion: tls.VersionTLS12}
}

// compose writes a plain-text message. Header values are encoded, so no
// value can add a header.
func (s *SMTP) compose(to *mail.Address, m message) []byte {
	var b bytes.Buffer
	id := make([]byte, 16)
	rand.Read(id)
	fmt.Fprintf(&b, "From: %s\r\n", s.from.String())
	fmt.Fprintf(&b, "To: %s\r\n", to.String())
	fmt.Fprintf(&b, "Subject: %s\r\n", mime.QEncoding.Encode("utf-8", m.Subject))
	fmt.Fprintf(&b, "Date: %s\r\n", time.Now().Format(time.RFC1123Z))
	fmt.Fprintf(&b, "Message-ID: <%s@%s>\r\n", hex.EncodeToString(id), domainOf(s.from.Address))
	b.WriteString("MIME-Version: 1.0\r\n")
	b.WriteString("Content-Type: text/plain; charset=utf-8\r\n")
	b.WriteString("Content-Transfer-Encoding: quoted-printable\r\n\r\n")
	qp := quotedprintable.NewWriter(&b)
	qp.Write([]byte(m.Text)) // Writes line breaks as CRLF.
	qp.Close()
	return b.Bytes()
}

func domainOf(address string) string {
	return address[strings.LastIndexByte(address, '@')+1:]
}
