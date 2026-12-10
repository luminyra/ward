#!/bin/sh
set -eu

root=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
cd "$root"
go_bin=${1:-go}
buf_bin=${2:-buf}
case "$go_bin" in
    */*) export PATH="$(dirname -- "$go_bin"):$PATH" ;;
esac
export GOWORK=${GOWORK:-off}

# The BSR does not host trans. Use the published module unless the caller
# selects a Go workspace for local development.
trans_module=github.com/luminyra/trans/proto
trans_version=v0.3.0

stage=$(mktemp -d)
trap 'find "$stage" -depth -delete' EXIT
trap 'exit 130' INT
trap 'exit 143' TERM
mkdir -p "$stage/api/ward/v1" "$stage/api/trans/v1"
cp buf.yaml buf.lock buf.gen.yaml "$stage/"
cp api/ward/v1/*.proto "$stage/api/ward/v1/"
if [ "$GOWORK" = off ]; then
    "$go_bin" mod download "$trans_module@$trans_version"
    cache=$("$go_bin" env GOMODCACHE)
    trans_dir="$cache/$trans_module@$trans_version/trans/v1"
else
    trans_dir=$("$go_bin" list -f '{{.Dir}}' "$trans_module/trans/v1")
    generator="$stage/protoc-gen-go-trans"
    "$go_bin" build -o "$generator" "$trans_module/cmd/protoc-gen-go-trans"
    sed "s|\[go, run, \"$trans_module/cmd/protoc-gen-go-trans@$trans_version\"\]|[\"$generator\"]|" \
        buf.gen.yaml > "$stage/buf.gen.yaml"
fi
cp "$trans_dir/access.proto" "$trans_dir/binding.proto" "$stage/api/trans/v1/"

(
    cd "$stage"
    "$buf_bin" lint --path api/ward/v1
    "$buf_bin" generate --path api/ward/v1
)
cp "$stage/api/ward/v1/"*.pb.go api/ward/v1/
