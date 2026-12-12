# Ward v0.1.0 handoff

Continue Round 19 from the Luminyra workspace. The specification is `design/ward-DESIGN.md`. Read it together with `design/identity-DESIGN.md` and use `srv/examples/service` as the assembly reference. The acceptance checklist is in section 19 of the Ward design. The Round 19 section of `CODEX-REPORT.md` has the commit list, test evidence, and design decisions.

## Working state

`ward/` is its own repository. The current `main` base is `da2cf10130d7ceafbba123ab65fd28eca0a0665f`. That commit passed the full workspace `make check`, with 90.1% handwritten statement coverage. The live checkout also contains substantial uncommitted work, including new files that a plain `git diff` will omit. Preserve that work before switching or resetting branches.

| Area | What to pick up |
| --- | --- |
| RPCs | All eight services and 39 access declarations are generated in `api/ward/v1`. There are 27 implemented handlers. Pending methods are `CreateTenant`; `CreateRole`, `GetRole`, `ListRoles`, `UpdateRole`, `DeleteRole`; and `CreateServiceAccount`, `GetServiceAccount`, `ListServiceAccounts`, `UpdateServiceAccount`, `DisableServiceAccount`, `DeleteServiceAccount`. |
| Core | `internal/auth`, `internal/keys`, `internal/store`, `internal/secret`, and `internal/guard` cover user authentication, OAuth client credentials, key rotation, sessions, and tenant scope checks. |
| Pending changes | `internal/admin` adds available management operations, including role assignments and client-secret rotation. `internal/audit` stages records and messages in the same Cask transaction. `internal/app` wires the shared service and has a process integration test. Its platform seeding and publisher are injected. The production `cmd/ward` is still absent. |
| Deploy and docs | `Dockerfile`, `deploy/compose.yaml`, `deploy/k8s/`, and the README quick start are in the worktree. Compose and Kubernetes configuration checks passed. The README curl sequence passed against a loopback HTTP fixture. No Ward image or production curl run was verified. |
| Branding | The three R2 images returned HTTP 200 with `image/webp` on the last check. The `.github` cover change is local commit `ec4cb22` in that separate repository. |

The workspace parent is a folder containing several Git repositories. Claude can use the existing `ward/` checkout directly. For a separate checkout, the workspace also contains `report-evidence/ward/handoff.patch`, which captures this handoff document and the pending Ward source and deployment changes. Apply it only to a clean checkout of the base commit above. Keep the sibling Luminyra repositories and the root `go.work` available for development.

## Dependencies and decisions that block acceptance

1. **PostgreSQL arrays in Cask.** `cask.Table` rejects a field of type `[]string`. Role and service-account scopes are PostgreSQL `text[]`. This blocks production platform bootstrap and normal CRUD for those resources. See `report-evidence/ward/04-cask-array.txt`. Ask the maintainer for the supported array adapter and read/write/pagination behavior. Preserve the schema. Apply the rule from Ward Design §2 that foundation gaps are resolved in the foundation or by a maintainer decision.
2. **Scope update payload.** Protobuf rejects `optional repeated string`. Omission and an explicit empty list must remain distinguishable for partial updates. The update messages currently omit scope changes. Confirm the wire shape with the maintainer before introducing a wrapper or other API.
3. **Production assembly.** `dove/nats.NewPublisher` takes an initialized JetStream client. Ask whether the foundation will supply the connection factory or whether Ward may explicitly import the existing NATS SDK for wiring. `obs/telemetry` exposes standard instrumentation, while the three business counters still need an approved meter interface. Consul needs a reachable advertised gRPC host and port. The default bind address `:9090` does not supply that host.
4. **Docker.** OrbStack's Docker socket refused `/_ping`. `make check` reached the Compose-backed coverage stage and timed out. Once Docker responds, run the full check and integration suite before committing the pending stages. See `report-evidence/ward/11-deployment-check.txt`.
5. **Published builds.** The Go proxy returned 404 for Seal `v0.2.0`, trans RPC `v0.3.0`, and trans proto `v0.3.0`. The root `go.work` uses local copies of the three modules for development. Ward's own `go.mod` has no replacements. Keep the target versions and rerun standalone builds after release.

Other design questions are recorded in the report. The released REST gateway does not forward the gRPC `Cache-Control: no-store` response header, although native gRPC and the OAuth HTTP handler set it. The key-encryption format uses current and previous slots, and the production switch procedure requires maintainer confirmation before documenting or exercising a live rotation.

## Resuming and verifying

Start from `ward/` in the shared workspace:

```sh
go_bin="$(mise which go)"
workspace_file="$(realpath ../go.work)"
make fmt-check vet caskvet test GO="$go_bin" GOWORK="$workspace_file"
GOWORK="$workspace_file" "$go_bin" test -race ./...
GOWORK="$workspace_file" "$go_bin" test -race -tags=integration -run '^$' ./...
```

The last command compiles the Docker integration cases without exercising their database behavior. Once Docker is available, rerun:

```sh
make check GO="$go_bin" GOWORK="$workspace_file"
make integration GO="$go_bin" GOWORK="$workspace_file"
```

Use the full check to gate each stage commit. Use English Conventional Commits. After dependency releases, run `GOWORK=off "$go_bin" build ./...` and `GOWORK=off "$go_bin" test ./...`. Finish with the live Compose and README curl workflow, the full credential log scan, and at least 90% coverage. Update the Round 19 report with the measured results. Keep passwords, bearer tokens, client secrets, private keys, and encryption keys out of logs and test output.

The configured Ward upstream is `https://github.com/luminyra/ward.git`. GitHub returned HTTP 404 to the handoff account, and Git could not authenticate to read the refs. This handoff uses the local checkout and snapshot pending repository access.
