#!/bin/sh
set -eu

cd "$(dirname "$0")/.."

go_bin=${1:-go}
if [ "$#" -gt 0 ]; then shift; fi
project=ward-integration-$(openssl rand -hex 6)
WARD_POSTGRES_PASSWORD=$(openssl rand -hex 24)
export WARD_POSTGRES_PASSWORD
# Only postgres starts, but compose checks every service's settings.
export WARD_ISSUER=${WARD_ISSUER:-http://unused} WARD_SMTP_ADDR=${WARD_SMTP_ADDR:-unused:25} WARD_SMTP_FROM=${WARD_SMTP_FROM:-unused@example.test}
export GOWORK=${GOWORK:-off}

compose() {
    docker compose --project-name "$project" --file deploy/compose.yaml "$@"
}
cleanup() {
    compose down --volumes --remove-orphans
}

trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM

compose up --wait postgres
database=$(compose port postgres 5432)
WARD_TEST_DATABASE_URL="postgres://ward:$WARD_POSTGRES_PASSWORD@$database/ward?sslmode=disable"
export WARD_TEST_DATABASE_URL

"$go_bin" test -race -count=1 -tags=integration "$@" ./...
