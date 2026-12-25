package ward

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"testing"

	"github.com/luminyra/codec/toml"
	"github.com/luminyra/conf/conftest"
	"github.com/luminyra/ioc"
	"github.com/luminyra/sl"
)

// No secret of the configuration shows in the log or in an error, whether it
// is right, malformed or of the wrong type.
func TestHidesSecrets(t *testing.T) {
	program, _ := Program(noEnv)
	conftest.HidesSecrets(t, conftest.Secrets[Config]{
		Program: program,
		Encode:  toml.Marshal,
		Config: testTOML(t, "admin_token = \"operator-0123456789abcdef0123456789\"\n", `
[redis]
url = "redis://:hunter2@127.0.0.1:1"

[nats]
url = "nats://nats:hunter2@127.0.0.1:1"
`),
		Run: func(ctx context.Context, args []string, out io.Writer) error {
			cfg, err := LoadConfig(args, noEnv)
			if err != nil {
				return err
			}
			logger := sl.New(out, cfg.Log)
			logger.Info("ward starting", slog.Any("config", cfg))
			c := ioc.New()
			Register(c, cfg, logger)
			s, err := c.Resolve[*Service]()
			if err == nil {
				err = s.Run(ctx)
			}
			return errors.Join(err, c.Close(context.WithoutCancel(ctx)))
		},
	})
}
