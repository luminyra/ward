module github.com/luminyra/ward

go 1.27

require (
	github.com/jackc/pgx/v5 v5.13.0
	github.com/luminyra/cask v0.2.0
	github.com/luminyra/codec v0.2.0
	github.com/luminyra/coll v0.1.0
	github.com/luminyra/conc v0.1.0
	github.com/luminyra/conf v0.1.1
	github.com/luminyra/dove v0.1.0
	github.com/luminyra/dove/outbox v0.1.0
	github.com/luminyra/errs v0.1.0
	github.com/luminyra/fp v0.2.0
	github.com/luminyra/ioc v0.1.2
	github.com/luminyra/obs v0.1.1
	github.com/luminyra/obs/telemetry v0.3.0
	github.com/luminyra/resil v0.3.1
	github.com/luminyra/seal v0.2.0
	github.com/luminyra/sl v0.1.1
	github.com/luminyra/srv v0.2.0
	github.com/luminyra/tick v0.1.1
	github.com/luminyra/trans v0.3.0
	github.com/luminyra/trans/proto v0.3.0
	github.com/luminyra/trans/rest v0.1.2
	github.com/luminyra/trans/rpc v0.3.0
	github.com/luminyra/veto v0.1.0
	golang.org/x/crypto v0.59.0
	google.golang.org/genproto/googleapis/api v0.0.0-20261202194610-22e8acf14972
	google.golang.org/genproto/googleapis/rpc v0.0.0-20261202194610-22e8acf14972
	google.golang.org/grpc v1.85.0
	google.golang.org/protobuf v1.36.12
)

require (
	github.com/cespare/xxhash/v2 v2.3.0 // indirect
	github.com/felixge/httpsnoop v1.1.0 // indirect
	github.com/go-logr/logr v1.4.4 // indirect
	github.com/go-logr/stdr v1.2.2 // indirect
	github.com/jackc/pgpassfile v1.0.0 // indirect
	github.com/jackc/pgservicefile v0.0.0-20240606120523-5a60cdf6a761 // indirect
	github.com/jackc/puddle/v2 v2.2.3 // indirect
	github.com/luminyra/cask/caskvet v0.1.0 // indirect
	github.com/luminyra/disc v0.1.0 // indirect
	github.com/luminyra/memo v0.1.1 // indirect
	github.com/luminyra/rx v0.2.0 // indirect
	go.opentelemetry.io/auto/sdk v1.2.2 // indirect
	go.opentelemetry.io/contrib/instrumentation/google.golang.org/grpc/otelgrpc v0.72.0 // indirect
	go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp v0.72.0 // indirect
	go.opentelemetry.io/otel v1.48.0 // indirect
	go.opentelemetry.io/otel/log v1.48.0 // indirect
	go.opentelemetry.io/otel/metric v1.48.0 // indirect
	go.opentelemetry.io/otel/trace v1.48.0 // indirect
	golang.org/x/mod v0.43.0 // indirect
	golang.org/x/net v0.63.0 // indirect
	golang.org/x/sync v0.25.0 // indirect
	golang.org/x/sys v0.50.0 // indirect
	golang.org/x/text v0.44.0 // indirect
	golang.org/x/tools v0.53.0 // indirect
)

tool github.com/luminyra/cask/caskvet/cmd/caskvet
