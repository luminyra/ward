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

compose up --wait postgres
database=$(compose port postgres 5432)
WARD_TEST_DATABASE_URL="postgres://ward:$password@$database/ward?sslmode=disable"
export WARD_TEST_DATABASE_URL

"$go_bin" test -race -count=1 -tags=integration "$@" ./...
