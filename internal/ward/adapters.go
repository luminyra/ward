package ward

import (
	"cmp"
	"context"
	"fmt"

	"github.com/luminyra/cask"
	"github.com/luminyra/cask/postgres"
	"github.com/luminyra/dove"
	"github.com/luminyra/dove/outbox"
	"github.com/luminyra/hail"
	"github.com/luminyra/ioc"
	"github.com/luminyra/obs/otelcask"
	"github.com/luminyra/obs/oteldove"
	"github.com/luminyra/obs/otelhail"
	"github.com/luminyra/obs/telemetry"
	"github.com/luminyra/resil"
	"github.com/luminyra/resil/redis"
	"github.com/luminyra/srv"
	"github.com/luminyra/ward/internal/adapter/changes"
	"github.com/luminyra/ward/internal/adapter/jwt"
	"github.com/luminyra/ward/internal/adapter/mail"
	"github.com/luminyra/ward/internal/adapter/password"
	"github.com/luminyra/ward/internal/adapter/persistence"
	"github.com/luminyra/ward/internal/adapter/sms"
	"github.com/luminyra/ward/internal/adapter/webhook"
	"github.com/luminyra/ward/internal/application/codes"
	"github.com/luminyra/ward/internal/application/usecase"
	"github.com/luminyra/ward/pkg/clock"
	goredis "github.com/redis/go-redis/v9"
)

func registerAdapters(c *ioc.Container) {
	registerAuthBus(c)
	c.Provide(func(c *ioc.Container) (*telemetry.Instruments, error) {
		cfg := c.Need[Config]()
		// The internal listener serves /metrics, so the metrics are kept for it.
		cfg.Telemetry.Prometheus = !cfg.Internal.Disabled
		return telemetry.Setup(context.Background(), cfg.Telemetry,
			telemetry.WithService("ward", ""), telemetry.WithErrorLogger(c.Need[baseLogger]().Logger))
	})
	c.Provide(func(c *ioc.Container) (*cask.DB, error) {
		cfg := c.Need[Config]().Database
		if err := checkDatabase(cfg); err != nil {
			return nil, srv.UsageError(err)
		}
		hook := otelcask.Hook(c.Need[*telemetry.Instruments]())
		return cask.Open(postgres.Driver, cfg, cask.Config{Dialect: cask.Postgres, Hook: hook})
	})
	c.Provide(func(c *ioc.Container) (*outbox.Outbox, error) {
		return outbox.New(c.Need[*cask.DB]().Pool(), outbox.Config{Dialect: outbox.Postgres})
	})
	c.Provide(func(c *ioc.Container) (invitationOutbox, error) {
		box, err := outbox.New(c.Need[*cask.DB]().Pool(), outbox.Config{Table: invitationTable, Dialect: outbox.Postgres})
		return invitationOutbox{box}, err
	})
	// Mail is staged in the transaction of the use case that sends it, and
	// the trace of that request continues in its delivery.
	c.Provide(func(c *ioc.Container) (*mail.Outbox, error) {
		db, box := c.Need[*cask.DB](), c.Need[*outbox.Outbox]()
		publisher := oteldove.Publisher(c.Need[*telemetry.Instruments](), box.TxPublisher(db.TxOf))
		return mail.NewOutbox(db, publisher, c.Need[*persistence.MailTemplateRepository](), c.Need[clock.Clock]()), nil
	})
	// Webhooks are staged likewise, in a queue of their own: a copy for
	// each webhook that takes the event, and with nats.url one in the event
	// outbox for NATS, all with the same ID.
	c.Provide(func(c *ioc.Container) (*hail.Queue, error) { return webhook.NewQueue(c.Need[*cask.DB]()) })
	c.Provide(func(c *ioc.Container) (webhookPublisher, error) {
		pub := webhook.NewPublisher(c.Need[*hail.Queue](), c.Need[*webhook.Webhooks]())
		if cfg := c.Need[Config]().NATS; cfg.URL != "" {
			pub = pub.WithNATS(c.Need[eventOutbox]().TxPublisher(c.Need[*cask.DB]().TxOf), cfg.SubjectPrefix)
		}
		return oteldove.Publisher(c.Need[*telemetry.Instruments](), pub), nil
	})
	// Every change to a user, a machine, a session's end or its push tokens
	// goes through a repository that raises its domain event in a unit of
	// work, which stages the event's messages through that publisher in the
	// change's transaction.
	c.Provide(func(c *ioc.Container) (*usecase.Unit, error) {
		return usecase.NewUnit(c.Need[*cask.DB](), c.Need[webhookPublisher](), webhook.Mapper(c.Need[*persistence.AppRepository]())), nil
	})
	c.Provide(func(c *ioc.Container) (*changes.Users, error) {
		return changes.NewUsers(c.Need[*persistence.UserRepository](), c.Need[*usecase.Unit](), c.Need[clock.Clock]()).
			WithMachines(c.Need[*changes.Machines]()), nil
	})
	// A deleted user's machines go with them.
	c.Provide(func(c *ioc.Container) (*changes.Machines, error) {
		return changes.NewMachines(c.Need[*persistence.MachineRepository](), c.Need[*usecase.Unit](), c.Need[clock.Clock]()), nil
	})
	// Text messages wait in a queue of their own for the SMS endpoint.
	c.Provide(func(c *ioc.Container) (textQueue, error) {
		q, err := sms.NewQueue(c.Need[*cask.DB](), otelhail.Inject(c.Need[*telemetry.Instruments]()))
		return textQueue{q}, err
	})
	// One-time codes go to addresses by mail and to numbers by text, both
	// staged with the challenge they answer.
	c.Provide(func(c *ioc.Container) (*codes.Service, error) {
		s := &codes.Service{
			Challenges: c.Need[*persistence.ChallengeRepository](),
			Mail:       c.Need[*mail.Outbox](),
			Sends:      c.Need[limits]().mail,
			Texts:      c.Need[limits]().texts,
			Guesses:    c.Need[limits]().codes,
			Tx:         c.Need[*cask.DB](),
			Clock:      c.Need[clock.Clock](),
		}
		if c.Need[Config]().SMS.Enabled {
			s.Text = sms.NewSender(c.Need[textQueue](), c.Need[clock.Clock]())
		}
		return s, nil
	})
	c.Provide(func(c *ioc.Container) (*changes.Sessions, error) {
		return changes.NewSessions(c.Need[*persistence.SessionRepository](), c.Need[*usecase.Unit](), c.Need[clock.Clock]()), nil
	})
	c.Provide(func(c *ioc.Container) (*changes.Pushes, error) {
		return changes.NewPushes(c.Need[*persistence.PushRepository](), c.Need[*usecase.Unit](), c.Need[clock.Clock]()), nil
	})
	// The per-account rate limits are counted in Redis or the database, so
	// that every instance counts against the same ones.
	c.Provide(func(c *ioc.Container) (*redis.CounterStore, error) {
		cfg := c.Need[Config]().Redis
		cfg.Prefix = cmp.Or(cfg.Prefix, "ward:")
		return redis.NewCounterStore(redis.CounterConfig{Client: c.Need[*goredis.Client](), Prefix: cfg.Prefix})
	})
	c.Provide(func(c *ioc.Container) (rateCounters, error) {
		if c.Need[Config]().Redis.URL != "" {
			return c.Need[*redis.CounterStore](), nil
		}
		return resil.NewSQLCounterStore(c.Need[*cask.DB]().Pool(), "rate_limits")
	})
	c.Provide(func(c *ioc.Container) (jwt.Keys, error) {
		keys, err := jwt.ParseKeys([]byte(c.Need[Config]().Tokens.SigningKeys))
		if err != nil {
			return jwt.Keys{}, srv.UsageError(fmt.Errorf("tokens.signing_keys: %w", err))
		}
		return keys, nil
	})
	c.Provide(func(*ioc.Container) (*password.Argon2Hasher, error) {
		return password.NewArgon2Hasher(), nil
	})
	// The repositories that several use cases share.
	c.Provide(func(c *ioc.Container) (*persistence.FactorRepository, error) {
		box, err := c.Need[Config]().Factors.keyring()
		if err != nil {
			return nil, err
		}
		return persistence.NewFactorRepository(c.Need[*cask.DB](), box), nil
	})
	repository(c, persistence.NewAppRepository)
	repository(c, persistence.NewOrgRepository)
	repository(c, persistence.NewIdentityRepository)
	repository(c, persistence.NewFlowRepository)
	repository(c, persistence.NewPendingRepository)
	repository(c, persistence.NewDeviceLoginRepository)
	repository(c, persistence.NewPasskeyRepository)
	repository(c, persistence.NewCodeRepository)
	repository(c, persistence.NewClientRepository)
	repository(c, persistence.NewPasskeyChallengeRepository)
	repository(c, persistence.NewChallengeRepository)
	repository(c, persistence.NewSessionRepository)
	repository(c, persistence.NewPushRepository)
	repository(c, persistence.NewLinkTokenRepository)
	repository(c, persistence.NewEventRepository)
	repository(c, persistence.NewMailTemplateRepository)
	repository(c, persistence.NewIconRepository)
	repository(c, persistence.NewAppEventRepository)
	repository(c, persistence.NewMachineRepository)
	repository(c, persistence.NewUserRepository)
	repository(c, persistence.NewReportRepository)
}

// rateCounters is where the rate limits that instances share are counted,
// which housekeeping sweeps.
type rateCounters interface {
	resil.CounterStore
	DeleteExpired(ctx context.Context) (int64, error)
}

// invitationOutbox holds the confirmations of redeemed invitations that Beacon
// has yet to take. It is apart from mail, whose relay in a version of ward that
// knows no invitations would try to mail them.
type invitationOutbox struct{ *outbox.Outbox }

// invitationTable is its table, which migration 0003 creates.
const invitationTable = "invitation_outbox"

// textQueue is the queue of text messages, apart from that of webhooks.
type textQueue struct{ *hail.Queue }

// webhookPublisher stages webhooks in the transaction of the publishing
// context.
type webhookPublisher dove.Publisher

// repository registers the repository that newRepo builds on the database.
func repository[R any](c *ioc.Container, newRepo func(*cask.DB) R) {
	c.Provide(func(c *ioc.Container) (R, error) { return newRepo(c.Need[*cask.DB]()), nil })
}
