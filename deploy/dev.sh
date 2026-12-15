#!/bin/sh
# Writes the local configuration that compose.yaml runs ward with, once:
# ward.local.toml, a copy of ward.toml with a fresh database password,
# admin token, signing key and encryption key, and postgres-password, the same database
# password for PostgreSQL. An existing ward.local.toml is kept.
set -eu

cd "$(dirname "$0")"
if [ -e ward.local.toml ]; then
    echo "deploy/ward.local.toml exists; keeping it"
    exit 0
fi

key=$(mktemp)
trap 'rm -f "$key" ward.local.toml.tmp' EXIT
password=$(openssl rand -hex 24)
admin_token=$(openssl rand -hex 32)
encryption_key=$(openssl rand -base64 32)
openssl genpkey -algorithm EC -pkeyopt ec_paramgen_curve:P-256 -out "$key"

# Fill the empty secrets of the sections they belong to.
awk -v password="$password" -v admin_token="$admin_token" -v encryption="$encryption_key" -v key="$key" '
/^\[/                                       { section = $1 }
/^admin_token = ""/                         { print "admin_token = \"" admin_token "\""; next }
section == "[factors]" && /^encryption_keys = ""/ { print "encryption_keys = \"" encryption "\""; next }
section == "[database]" && /^password = ""/ { print "password = \"" password "\""; next }
section == "[tokens]" && /^signing_keys = ""/ {
    print "signing_keys = \047\047\047"
    while ((getline line < key) > 0) print line
    print "\047\047\047"
    next
}
{ print }
' ward.toml > ward.local.toml.tmp
printf '%s\n' "$password" > postgres-password
mv ward.local.toml.tmp ward.local.toml
echo "wrote deploy/ward.local.toml and deploy/postgres-password"
