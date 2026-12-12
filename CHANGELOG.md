# Changelog

## [Unreleased]

Planned release v0.1.0.

- Define and validate the ward configuration and embed the initial PostgreSQL schema.
- Add Argon2id password protection, opaque credential digests, and AES-256-GCM encryption for signing keys.
- Add a disposable PostgreSQL and NATS JetStream integration environment and the ward illustrations.
- Define access policies for the native gRPC services and their REST bindings.
- Add user sign-in, password changes, refresh replay detection, logout, and OAuth client credentials.
- Add signing-key rotation, tenant-scoped access checks, and transactional audit records.
- Add a non-root distroless image build and Kubernetes deployment templates.
