<img align="right" src="https://images.luminyra.dev/luminyra/github/ward/logo.webp" alt="A brass lock cylinder with a grooved keyway and a matching teal-inlaid key." width="96" height="96">

# ward

ward is the identity and access service for Luminyra. Its v0.1.0 design uses
short-lived access tokens, rotating user sessions, OAuth 2.0 client
credentials, and method access declarations in Protobuf. Each service
verifies the token it receives using the issuer's public keys.

<p align="center"><img src="https://images.luminyra.dev/luminyra/github/ward/cover.webp" alt="A brass lock cylinder and its matching teal-inlaid key rest on a walnut tray." width="640"></p>

## Development

The configuration, schema, password hashing, and encrypted key storage
primitives are available for local checks. Generating the service bindings
requires the published trans proto v0.3.0. Running the service also requires
seal v0.2.0 and trans RPC v0.3.0.

Use Go 1.27 or later and Docker Compose.

```sh
make check
make integration
```

`make integration` starts PostgreSQL 16 and NATS JetStream on ephemeral
loopback ports. At this stage it verifies the database migration. The
Compose project, containers, and volumes are removed when the check ends.

With Buf installed and the required trans proto release available, run
`make generate` from the ward checkout. Buf reads Google APIs from the
locked registry dependency and trans annotations from the published Go
module. Generated files belong in `api/ward/v1`.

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
