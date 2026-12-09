CREATE TABLE tenants (
    id uuid PRIMARY KEY,
    slug text NOT NULL UNIQUE CHECK (slug ~ '^[a-z0-9](?:[a-z0-9-]{0,38}[a-z0-9])?$'),
    name text NOT NULL,
    status text NOT NULL CHECK (status IN ('active', 'suspended')),
    created_at timestamptz NOT NULL,
    updated_at timestamptz NOT NULL,
    version bigint NOT NULL CHECK (version > 0)
);

CREATE TABLE users (
    id uuid PRIMARY KEY,
    tenant_id uuid NOT NULL REFERENCES tenants(id) ON DELETE RESTRICT,
    email text NOT NULL,
    display_name text NOT NULL,
    status text NOT NULL CHECK (status IN ('active', 'disabled')),
    password_hash text NOT NULL,
    password_changed_at timestamptz NOT NULL,
    must_change_password boolean NOT NULL,
    created_at timestamptz NOT NULL,
    updated_at timestamptz NOT NULL,
    version bigint NOT NULL CHECK (version > 0)
);

CREATE UNIQUE INDEX users_tenant_email ON users (tenant_id, lower(email));

CREATE TABLE roles (
    id uuid PRIMARY KEY,
    tenant_id uuid NOT NULL REFERENCES tenants(id) ON DELETE RESTRICT,
    name text NOT NULL,
    description text NOT NULL,
    scopes text[] NOT NULL,
    builtin boolean NOT NULL,
    created_at timestamptz NOT NULL,
    updated_at timestamptz NOT NULL,
    version bigint NOT NULL CHECK (version > 0),
    UNIQUE (tenant_id, name)
);

CREATE TABLE user_roles (
    user_id uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    role_id uuid NOT NULL REFERENCES roles(id) ON DELETE CASCADE,
    created_at timestamptz NOT NULL,
    PRIMARY KEY (user_id, role_id)
);

CREATE INDEX user_roles_by_role ON user_roles (role_id, user_id);

CREATE TABLE service_accounts (
    id uuid PRIMARY KEY,
    tenant_id uuid NOT NULL REFERENCES tenants(id) ON DELETE RESTRICT,
    client_id text NOT NULL UNIQUE CHECK (client_id ~ '^wsa_[A-Za-z0-9_-]{22}$'),
    name text NOT NULL,
    secret_hash bytea NOT NULL CHECK (octet_length(secret_hash) = 32),
    previous_secret_hash bytea CHECK (octet_length(previous_secret_hash) = 32),
    previous_expires_at timestamptz,
    scopes text[] NOT NULL,
    status text NOT NULL CHECK (status IN ('active', 'disabled')),
    last_used_at timestamptz,
    created_at timestamptz NOT NULL,
    updated_at timestamptz NOT NULL,
    version bigint NOT NULL CHECK (version > 0),
    CHECK ((previous_secret_hash IS NULL) = (previous_expires_at IS NULL))
);

CREATE INDEX service_accounts_by_tenant ON service_accounts (tenant_id, created_at DESC);

CREATE TABLE sessions (
    id uuid PRIMARY KEY,
    tenant_id uuid NOT NULL REFERENCES tenants(id) ON DELETE RESTRICT,
    user_id uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    created_at timestamptz NOT NULL,
    last_used_at timestamptz NOT NULL,
    idle_expires_at timestamptz NOT NULL,
    expires_at timestamptz NOT NULL,
    revoked_at timestamptz,
    revoke_reason text CHECK (revoke_reason IN ('logout', 'reuse', 'password_changed', 'user_disabled', 'admin')),
    user_agent text NOT NULL,
    ip inet,
    CHECK (idle_expires_at <= expires_at),
    CHECK ((revoked_at IS NULL) = (revoke_reason IS NULL))
);

CREATE INDEX sessions_by_user ON sessions (tenant_id, user_id, created_at DESC);
CREATE INDEX sessions_idle_expiration ON sessions (idle_expires_at);
CREATE INDEX sessions_expiration ON sessions (expires_at);

CREATE TABLE refresh_tokens (
    hash bytea PRIMARY KEY CHECK (octet_length(hash) = 32),
    session_id uuid NOT NULL REFERENCES sessions(id) ON DELETE CASCADE,
    created_at timestamptz NOT NULL,
    used_at timestamptz
);

CREATE INDEX refresh_tokens_by_session ON refresh_tokens (session_id);
CREATE UNIQUE INDEX refresh_tokens_one_unused ON refresh_tokens (session_id) WHERE used_at IS NULL;

CREATE TABLE signing_keys (
    kid text PRIMARY KEY,
    alg text NOT NULL CHECK (alg IN ('EdDSA', 'ES256')),
    private_enc bytea NOT NULL,
    not_before timestamptz NOT NULL,
    not_after timestamptz,
    created_at timestamptz NOT NULL,
    CHECK (not_after IS NULL OR not_after > not_before)
);

CREATE UNIQUE INDEX signing_keys_one_open_end ON signing_keys ((1)) WHERE not_after IS NULL;
CREATE INDEX signing_keys_expiration ON signing_keys (not_after) WHERE not_after IS NOT NULL;

CREATE TABLE login_failures (
    key text PRIMARY KEY,
    failures integer NOT NULL CHECK (failures > 0),
    window_start timestamptz NOT NULL,
    locked_until timestamptz
);

CREATE INDEX login_failures_by_window ON login_failures (window_start);

CREATE TABLE audit_events (
    id uuid PRIMARY KEY,
    tenant_id uuid REFERENCES tenants(id) ON DELETE RESTRICT,
    actor_kind text NOT NULL CHECK (actor_kind IN ('user', 'service', 'system')),
    actor_id uuid,
    action text NOT NULL,
    target_kind text NOT NULL,
    target_id uuid,
    outcome text NOT NULL CHECK (outcome IN ('success', 'failure')),
    ip inet,
    detail jsonb NOT NULL,
    created_at timestamptz NOT NULL
);

CREATE INDEX audit_events_tenant_created ON audit_events (tenant_id, created_at DESC);
CREATE INDEX audit_events_created ON audit_events (created_at);

CREATE TABLE tick_claims (
    key text PRIMARY KEY,
    expires_at timestamptz NOT NULL
);

CREATE INDEX tick_claims_expiration ON tick_claims (expires_at);

CREATE TABLE IF NOT EXISTS dove_outbox_lanes (lane INTEGER PRIMARY KEY);
INSERT INTO dove_outbox_lanes(lane) VALUES (-1) ON CONFLICT(lane) DO NOTHING;
CREATE TABLE IF NOT EXISTS dove_outbox (seq BIGSERIAL PRIMARY KEY, lane INTEGER NOT NULL, envelope BYTEA NOT NULL, sent BIGINT NULL);
CREATE INDEX IF NOT EXISTS dove_outbox_pending ON dove_outbox(lane,sent,seq);
CREATE TABLE IF NOT EXISTS dove_outbox_dedup (claim_key CHAR(64) PRIMARY KEY, owner VARCHAR(64) NOT NULL, done INTEGER NOT NULL, expires BIGINT NOT NULL);
