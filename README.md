<img align="right" src="https://images.luminyra.dev/luminyra/github/ward/logo.webp" alt="A brass lock cylinder with a grooved keyway and a matching teal-inlaid key." width="96" height="96">

# ward

ward is the identity and access service for Luminyra. Its v0.1.0 design uses
short-lived access tokens, rotating user sessions, OAuth 2.0 client
credentials, and method access declarations in Protobuf. Each service
verifies the token it receives using the issuer's public keys.

<p align="center"><img src="https://images.luminyra.dev/luminyra/github/ward/cover.webp" alt="A brass lock cylinder and its matching teal-inlaid key rest on a walnut tray." width="640"></p>

## Local quick start

This workflow requires a buildable Ward command and the published modules
listed under Development. Run it in a disposable checkout with Docker
Compose, `curl`, `jq`, and OpenSSL. Keep the generated database password and
encryption key when reusing a Compose volume. Use the platform administrator
credentials only for this local environment.

```sh
set +x
export WARD_POSTGRES_PASSWORD="$(openssl rand -hex 24)"
export WARD_KEK="$(openssl rand -base64 32)"
export WARD_BOOTSTRAP_EMAIL=admin@example.test
printf 'Initial administrator password: '
IFS= read -r -s WARD_BOOTSTRAP_PASSWORD
printf '\n'
export WARD_BOOTSTRAP_PASSWORD
docker compose -f deploy/compose.yaml up --build --wait
curl --fail --silent --show-error --retry 20 --retry-all-errors \
  --output /dev/null http://127.0.0.1:8080/readyz
```

Use an initial password and a replacement password that meet the configured
password policy. The first login issues a password-change-only token. After
changing the password, sign in with the replacement to get the management
scopes. This workflow keeps response credentials in a private temporary
directory and removes them on exit.

```sh
(
  set -e
  set +x
  umask 077
  work="$(mktemp -d)"
  trap 'rm -f "$work/session.json" "$work/refreshed.json" "$work/bearer.conf"; rmdir "$work"' EXIT
  base=http://127.0.0.1:8080

  post_json() {
    curl --silent --show-error --fail --header 'Content-Type: application/json' \
      --data-binary @- "$@"
  }

  jq -n '{tenant:"platform", email:env.WARD_BOOTSTRAP_EMAIL,
    password:env.WARD_BOOTSTRAP_PASSWORD}' |
    post_json "$base/v1/auth:login" > "$work/session.json"
  jq -er '"header = \"Authorization: Bearer " + .accessToken + "\""' \
    "$work/session.json" > "$work/bearer.conf"

  printf 'Replacement administrator password: '
  IFS= read -r -s WARD_LOCAL_NEW_PASSWORD
  printf '\n'
  export WARD_LOCAL_NEW_PASSWORD
  jq -n '{currentPassword:env.WARD_BOOTSTRAP_PASSWORD,
    newPassword:env.WARD_LOCAL_NEW_PASSWORD}' |
    post_json --config "$work/bearer.conf" --output /dev/null "$base/v1/me:changePassword"

  jq -n '{tenant:"platform", email:env.WARD_BOOTSTRAP_EMAIL,
    password:env.WARD_LOCAL_NEW_PASSWORD}' |
    post_json "$base/v1/auth:login" > "$work/session.json"
  jq -er '"header = \"Authorization: Bearer " + .accessToken + "\""' \
    "$work/session.json" > "$work/bearer.conf"
  curl --silent --show-error --fail --config "$work/bearer.conf" "$base/v1/tenants" |
    jq -e '.tenants[] | select(.slug == "platform") | {id, slug}'

  jq '{refreshToken}' "$work/session.json" |
    post_json "$base/v1/auth:refresh" > "$work/refreshed.json"
  jq '{refreshToken}' "$work/refreshed.json" |
    post_json --output /dev/null "$base/v1/auth:logout"
)
```

Stop the local services with `docker compose -f deploy/compose.yaml down`.

## Development

Standalone builds require Seal v0.2.0 and trans RPC and proto v0.3.0.

Use Go 1.27 or later and Docker Compose.

```sh
make check
make integration
```

The integration suite starts PostgreSQL 16 and NATS JetStream on ephemeral
loopback ports. `make check` runs the suite with the race detector and
measures coverage across handwritten packages. The Compose project,
containers, and volumes are removed when the suite ends.

With Buf installed and the required trans proto release available, run
`make generate` from the ward checkout. Buf reads Google APIs from the
locked registry dependency and trans annotations from the published Go
module. Generated files belong in `api/ward/v1`.

For development in the Luminyra workspace, pass the workspace file explicitly
to use the checked-out foundation libraries.

```sh
make generate GO="$(mise which go)" GOWORK="$(realpath ../go.work)"
make check GO="$(mise which go)" GOWORK="$(realpath ../go.work)"
```

<p align="center"><a href="https://images.luminyra.dev/luminyra/github/ward/demo.webp"><img src="https://images.luminyra.dev/luminyra/github/ward/demo.webp" alt="A login with tenant, email, and password yields a 15-minute access token with tenant and scopes. Each service verifies it through JWKS." width="760"></a></p>

## Configuration

| Variable | Default | Purpose |
| --- | --- | --- |
| `WARD_DATABASE_URL` | Required | PostgreSQL data source |
| `WARD_ISSUER` | Required | HTTPS issuer URL. Loopback HTTP is accepted for tests. |
| `WARD_AUDIENCE` | `api` | Comma-separated accepted audiences |
| `WARD_FIRST_PARTY_CLIENT_ID` | `ward` | Client ID included in user access tokens |
| `WARD_KEK` | Required | Base64-encoded 32-byte encryption key |
| `WARD_KEK_PREVIOUS` | Empty | Previous encryption key during a rotation |
| `WARD_HTTP_ADDR` | `:8080` | HTTP listener |
| `WARD_GRPC_ADDR` | `:9090` | Native gRPC listener |
| `WARD_NATS_URL` | Required | NATS connection URL |
| `WARD_CONSUL_ADDR` | Empty | Optional Consul address |
| `WARD_SIGNING_ALG` | `EdDSA` | JWT signing algorithm. `ES256` is also supported. |
| `WARD_ACCESS_TTL` | `15m` | Access token lifetime, between 1 and 60 minutes |
| `WARD_SESSION_IDLE` | `336h` | Idle session lifetime |
| `WARD_SESSION_MAX` | `720h` | Maximum session lifetime from login |
| `WARD_LOCKOUT_THRESHOLD` | `5` | Failed attempts per account before lockout |
| `WARD_LOCKOUT_WINDOW` | `15m` | Time window for counting failed attempts |
| `WARD_LOCKOUT_DURATION` | `15m` | Time before an account unlocks |
| `WARD_AUTH_RATE` | `50` | Authentication calls per second per replica |
| `WARD_AUTH_BURST` | `100` | Per-replica burst capacity |
| `WARD_AUDIT_RETENTION` | `8760h` | Audit retention |
| `WARD_BOOTSTRAP_EMAIL` | Empty | Initial platform administrator email |
| `WARD_BOOTSTRAP_PASSWORD` | Empty | Initial platform administrator password |

Supply credentials through your secret store. A supported environment
variable can also be supplied through a mounted file using its `_FILE`
variant.

## Consuming Ward identities

Declare the scope needed by each RPC and verify the request before applying
that declaration. For example, an order reader can require `orders.read`.

```proto
import "trans/v1/access.proto";

service Orders {
  rpc GetOrder(GetOrderRequest) returns (Order) {
    option (trans.v1.access) = {scopes: ["orders.read"]};
  }
}
```

Use `seal`, `trans/rpc`, and `trans/rpc/mw` to configure the consumer's
gRPC endpoint. Set the issuer and audience to the values used by Ward.

```go
verifier, err := seal.NewVerifier(seal.VerifierConfig{
    Issuer:   "https://ward.example.com",
    Audience: []string{"api"},
    Keys: seal.JWKS("https://ward.example.com/.well-known/jwks.json", seal.JWKSConfig{}),
})
if err != nil {
    return err
}
unary, stream := mw.ServerChain(mw.Authenticate(verifier.Authenticate), mw.Authorize(seal.RequireScopes))
endpoint := rpc.NewEndpoint(":9090", rpc.Options{UnaryInterceptors: unary, StreamInterceptors: stream})
```

Receive a client ID and secret from the administrator who provisions the
service account. Load them from the service's secret store. The same
outbound gRPC client can forward a verified user's token and get a service
token for work started without an incoming request.

```go
fallback, err := seal.ClientCredentials(seal.ClientConfig{
    TokenURL: "https://ward.example.com/oauth2/token",
    ClientID: clientID, ClientSecret: clientSecret,
    Scopes: []string{"orders.read"},
})
if err != nil {
    return err
}
outUnary, outStream := mw.ClientChain(mw.Bearer(seal.Forward(fallback)))
downstream, err := rpc.Dial("orders.example.com:443", rpc.ClientOptions{
    TLS: &tls.Config{MinVersion: tls.VersionTLS12},
    UnaryInterceptors: outUnary,
    StreamInterceptors: outStream,
})
if err != nil {
    return err
}
```

Use the authenticated request context when calling downstream. In an event
publisher, get identity from `seal.FromContext(ctx)` in one place and set
the `tenant` and `subject` fields on each `dove.Message.Headers` map. Those
headers describe event provenance. Authorize requests using verified token
claims at each service.

## Session and signing key operation

Serialise refresh requests per session. A successful refresh replaces the
refresh token. If a consumed token is used again, Ward revokes the session
and the client must sign in again.

A signing-key rotation publishes the successor immediately. The successor
starts signing two hours later. The previous key remains in JWKS for one
more hour so consumers can verify tokens issued before the switch.

## Kubernetes

The manifests in `deploy/k8s` describe a two-replica deployment backed by
external PostgreSQL and NATS JetStream. Set the deployment image to the
Ward image available to your cluster. Set `WARD_ISSUER` to the HTTPS URL
clients will use, and populate a `ward` Secret using the names in
`secret.example.yaml`. Supply the platform administrator bootstrap values
for an empty database. Keep production values in your secret store.
