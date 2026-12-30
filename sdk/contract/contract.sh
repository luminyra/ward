#!/bin/sh
# Runs the user clients against a real ward on a throwaway PostgreSQL.
# Takes the languages to run: typescript, kotlin or swift, the first two by
# default. Needs Docker, Go and the tools of those languages.
set -eu

cd "$(dirname "$0")/../.."

WARD_CLIENTS=${*:-typescript kotlin}
image=$(sed -n 's/^ *image: \(postgres:.*\)$/\1/p' deploy/compose.yaml)
password=$(openssl rand -hex 24)
export WARD_CLIENTS
database=$(POSTGRES_PASSWORD=$password docker run --detach --rm --env POSTGRES_PASSWORD \
    --env POSTGRES_USER=ward --publish 127.0.0.1::5432 "$image")
trap 'docker stop --time 1 "$database" > /dev/null' EXIT
trap 'exit 130' INT
trap 'exit 143' TERM

# Over TCP, as the server that sets up the data directory listens on a socket only.
tries=0
until docker exec "$database" pg_isready --quiet --host 127.0.0.1 --username ward; do
    tries=$((tries + 1))
    [ "$tries" -lt 60 ] || { echo "PostgreSQL did not start" >&2; exit 1; }
    sleep 1
done
WARD_TEST_DATABASE_URL="postgres://ward:$password@$(docker port "$database" 5432/tcp)/ward?sslmode=disable"
export WARD_TEST_DATABASE_URL

GOWORK=${GOWORK:-off} go test -count=1 -tags=integration -run '^TestClients$' -v ./sdk/contract
