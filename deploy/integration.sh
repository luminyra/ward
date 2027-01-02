#!/bin/sh
set -eu

cd "$(dirname "$0")/.."

go_bin=${1:-go}
if [ "$#" -gt 0 ]; then shift; fi
project=ward-integration-$(openssl rand -hex 6)
export GOWORK=${GOWORK:-off}

# A throwaway database password, given to Compose's PostgreSQL through an
# override of its secret, so the developer's deploy/postgres-password is
# neither needed nor touched.
scratch=$(mktemp -d)
password=$(openssl rand -hex 24)
printf '%s\n' "$password" > "$scratch/postgres-password"
chmod 644 "$scratch/postgres-password"
cat > "$scratch/compose.yaml" <<YAML
services:
  redis:
    ports:
      - target: 6379
        host_ip: 127.0.0.1
  nats:
    ports:
      - target: 4222
        host_ip: 127.0.0.1
secrets:
  postgres_password:
    file: $scratch/postgres-password
YAML

compose() {
    docker compose --project-name "$project" --file deploy/compose.yaml --file "$scratch/compose.yaml" "$@"
}
cleanup() {
    compose down --volumes --remove-orphans
    rm -rf "$scratch"
}

trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM

compose up --wait postgres redis nats
database=$(compose port postgres 5432)
WARD_TEST_REDIS_URL="redis://$(compose port redis 6379)/0"
export WARD_TEST_REDIS_URL
WARD_TEST_NATS_URL="nats://$(compose port nats 4222)"
export WARD_TEST_NATS_URL
WARD_TEST_DATABASE_URL="postgres://ward:$password@$database/ward?sslmode=disable"
export WARD_TEST_DATABASE_URL

# Each parallel test runs a ward with connections of its own to PostgreSQL.
"$go_bin" test -race -count=1 -parallel=4 -tags=integration "$@" ./...
