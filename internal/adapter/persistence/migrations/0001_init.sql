-- ward's schema. Until 1.0 this migration changes in place instead of
-- gaining new ones. The tables of dove, hail and resil are their libraries'
-- Schema statements, written out; migrations_test checks that they match.

-- A pool holds the accounts of the apps that share them.
CREATE TABLE pools (
    id uuid PRIMARY KEY
);

-- Clients name an app by its id.
CREATE TABLE apps (
    id                        uuid        PRIMARY KEY,
    pool_id                   uuid        NOT NULL REFERENCES pools (id),
    name                      text        NOT NULL,
    -- App pages that emails link to; empty when unset. An empty
    -- change_email_url turns changing the address off.
    verify_email_url          text        NOT NULL DEFAULT '',
    reset_password_url        text        NOT NULL DEFAULT '',
    change_email_url          text        NOT NULL DEFAULT '',
    -- The kinds of identifier a new account may be made with, and the ways
    -- users may sign in, comma-separated.
    sign_up                   text        NOT NULL DEFAULT 'email',
    sign_in                   text        NOT NULL DEFAULT 'password',
    -- The login policy: the conflict rule of each platform that has one, as
    -- a JSON object such as {"ios": "replace"}, and at most how many
    -- sessions a user may have open, zero for no limit.
    platform_rules            jsonb       NOT NULL DEFAULT '{}',
    max_sessions              integer     NOT NULL DEFAULT 0 CHECK (max_sessions >= 0),
    -- An app takes passkeys of one domain, from origins it names or by
    -- default.
    passkey_rp_id             text        NOT NULL DEFAULT '',
    passkey_origins           text        NOT NULL DEFAULT '',
    -- Where ward's login page may send a browser back to, space-separated.
    redirect_uris             text        NOT NULL DEFAULT '',
    post_logout_redirect_uris text        NOT NULL DEFAULT '',
    -- The OpenID Providers the app signs users in with, as a JSON array.
    providers                 text        NOT NULL DEFAULT '[]',
    -- The URL of a picture that a user has by key, with {key} in its place;
    -- empty when unset.
    picture_url               text        NOT NULL DEFAULT '',
    -- The digest of the app's icon, whose images are in app_icons; empty
    -- without one.
    icon                      text        NOT NULL DEFAULT '',
    created_at                timestamptz NOT NULL
);
CREATE INDEX apps_pool ON apps (pool_id);

-- The apps' icons, as square PNG images that ward encoded itself, by their
-- width in pixels.
CREATE TABLE app_icons (
    app_id uuid    NOT NULL REFERENCES apps (id) ON DELETE CASCADE,
    size   integer NOT NULL,
    digest text    NOT NULL,
    image  bytea   NOT NULL,
    PRIMARY KEY (app_id, size)
);

-- Browser origins allowed to call ward for an app, normalized as
-- scheme://host[:port].
CREATE TABLE app_origins (
    app_id uuid NOT NULL REFERENCES apps (id) ON DELETE CASCADE,
    origin text NOT NULL,
    PRIMARY KEY (app_id, origin)
);
CREATE INDEX app_origins_origin ON app_origins (origin);

-- Backend credentials. Only a SHA-256 digest of each key is stored. That of one
-- that only reads is made in another way, so that neither this column nor a ward
-- that does not know it turns it into a full one: read_only says what it is.
CREATE TABLE secret_keys (
    id         uuid        PRIMARY KEY,
    app_id     uuid        NOT NULL REFERENCES apps (id) ON DELETE CASCADE,
    digest     bytea       NOT NULL UNIQUE CHECK (octet_length(digest) = 32),
    hint       text        NOT NULL,
    created_at timestamptz NOT NULL,
    revoked_at timestamptz,
    read_only  boolean     NOT NULL DEFAULT false
);
CREATE INDEX secret_keys_app ON secret_keys (app_id, created_at);

-- The emails that apps word themselves, in place of ward's.
CREATE TABLE mail_templates (
    app_id  uuid NOT NULL REFERENCES apps (id) ON DELETE CASCADE,
    name    text NOT NULL,
    subject text NOT NULL,
    body    text NOT NULL,
    PRIMARY KEY (app_id, name)
);

-- An app's webhooks, each with its URL, its secrets, the event types it
-- takes and a switch.
CREATE TABLE app_webhooks (
    id                         uuid        PRIMARY KEY,
    app_id                     uuid        NOT NULL REFERENCES apps (id) ON DELETE CASCADE,
    url                        text        NOT NULL,
    -- The patterns of the types it takes, space-separated; empty takes all.
    event_types                text        NOT NULL DEFAULT '',
    description                text        NOT NULL DEFAULT '',
    -- Whether events are sent to it; one that is not enabled is sent nothing.
    enabled                    boolean     NOT NULL DEFAULT false,
    -- The whsec_ secret that signs, and the one it replaced, which also
    -- signs until previous_secret_expires_at.
    secret                     text        NOT NULL,
    previous_secret            text        NOT NULL DEFAULT '',
    previous_secret_expires_at timestamptz NULL,
    created_at                 timestamptz NOT NULL,
    updated_at                 timestamptz NOT NULL
);
CREATE INDEX app_webhooks_app ON app_webhooks (app_id, id);

CREATE TABLE users (
    id            uuid        PRIMARY KEY,
    pool_id       uuid        NOT NULL REFERENCES pools (id),
    display_name  text        NOT NULL,
    -- An https URL, or a key that the apps understand; empty for none.
    picture       text        NOT NULL DEFAULT '',
    password_hash text        NOT NULL,
    -- Whether the password was given to the user, who must choose their own
    -- at the first sign-in with it.
    password_temporary boolean NOT NULL DEFAULT false,
    status        text        NOT NULL CHECK (status IN ('active', 'disabled')),
    created_at    timestamptz NOT NULL,
    updated_at    timestamptz NOT NULL,
    version       bigint      NOT NULL CHECK (version > 0)
);
-- The operator pages through one pool's users in order of ID.
CREATE INDEX users_pool ON users (pool_id, id);

-- What names an account. A user has at most one identifier of each kind, and
-- no two users of a pool have one with the same key, its value in lower case.
CREATE TABLE identifiers (
    user_id     uuid        NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    kind        text        NOT NULL CHECK (kind IN ('email', 'username', 'phone')),
    pool_id     uuid        NOT NULL,
    value       text        NOT NULL,
    key         text        NOT NULL,
    verified_at timestamptz,
    PRIMARY KEY (user_id, kind),
    CONSTRAINT identifiers_unique UNIQUE (pool_id, kind, key)
);

-- A provider's subject that signs in to an account of a pool.
CREATE TABLE identities (
    id         uuid        PRIMARY KEY,
    user_id    uuid        NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    pool_id    uuid        NOT NULL REFERENCES pools (id) ON DELETE CASCADE,
    provider   text        NOT NULL,
    issuer     text        NOT NULL,
    subject    text        NOT NULL,
    email      text        NOT NULL,
    created_at timestamptz NOT NULL,
    CONSTRAINT identities_subject UNIQUE (pool_id, issuer, subject)
);
CREATE INDEX identities_user ON identities (user_id);

-- The openid of a WeChat user in each WeChat app they signed in with, which
-- WeChat Pay asks for. An openid is one person's in its app, so no two
-- identities of a pool share one.
CREATE TABLE identity_openids (
    identity_id uuid NOT NULL REFERENCES identities (id) ON DELETE CASCADE,
    pool_id     uuid NOT NULL,
    app_id      text NOT NULL,
    openid      text NOT NULL,
    PRIMARY KEY (identity_id, app_id),
    CONSTRAINT identity_openids_unique UNIQUE (pool_id, app_id, openid)
);

-- Sign-ins with a provider under way, kept by the digest of the token that
-- the browser holds: first for the provider's answer, then, if it names no
-- account, for the one it is to be linked to.
CREATE TABLE identity_flows (
    digest     bytea       PRIMARY KEY,
    app_id     uuid        NOT NULL REFERENCES apps (id) ON DELETE CASCADE,
    provider   text        NOT NULL,
    query      text        NOT NULL,
    nonce      text        NOT NULL,
    verifier   text        NOT NULL,
    -- The WeChat app of a WeChat provider's sign-in, open or mp; empty for
    -- others.
    variant    text        NOT NULL DEFAULT '',
    link_to    uuid        REFERENCES users (id) ON DELETE CASCADE,
    -- The identity that waits, as JSON, or null while ward waits for one.
    external   text,
    expires_at timestamptz NOT NULL
);
CREATE INDEX identity_flows_expires_at ON identity_flows (expires_at);

-- Organizations group the users of a pool. Roles are words an app chooses,
-- space-separated.
CREATE TABLE organizations (
    id         uuid        PRIMARY KEY,
    pool_id    uuid        NOT NULL REFERENCES pools (id) ON DELETE CASCADE,
    name       text        NOT NULL,
    created_at timestamptz NOT NULL
);
CREATE INDEX organizations_pool ON organizations (pool_id, id);

CREATE TABLE organization_members (
    organization_id uuid        NOT NULL REFERENCES organizations (id) ON DELETE CASCADE,
    user_id         uuid        NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    roles           text        NOT NULL,
    joined_at       timestamptz NOT NULL,
    PRIMARY KEY (organization_id, user_id)
);
CREATE INDEX organization_members_user ON organization_members (user_id);

CREATE TABLE app_roles (
    app_id  uuid NOT NULL REFERENCES apps (id) ON DELETE CASCADE,
    user_id uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    roles   text NOT NULL,
    PRIMARY KEY (app_id, user_id)
);
CREATE INDEX app_roles_user ON app_roles (user_id);

-- Machines: principals of an app that are not people, such as AI agents,
-- bots and executors. Their roles and scopes are space-separated.
CREATE TABLE machines (
    id                 uuid        PRIMARY KEY,
    app_id             uuid        NOT NULL REFERENCES apps (id) ON DELETE CASCADE,
    pool_id            uuid        NOT NULL REFERENCES pools (id) ON DELETE CASCADE,
    kind               text        NOT NULL,
    display_name       text        NOT NULL,
    -- The user who owns it, or null when the app's backend does.
    owner_id           uuid        REFERENCES users (id) ON DELETE CASCADE,
    organization_id    uuid        REFERENCES organizations (id) ON DELETE SET NULL,
    roles              text        NOT NULL DEFAULT '',
    organization_roles text        NOT NULL DEFAULT '',
    scopes             text        NOT NULL DEFAULT '',
    disabled           boolean     NOT NULL DEFAULT false,
    created_at         timestamptz NOT NULL,
    updated_at         timestamptz NOT NULL
);
CREATE INDEX machines_app ON machines (app_id, id);
CREATE INDEX machines_owner ON machines (owner_id) WHERE owner_id IS NOT NULL;
CREATE INDEX machines_organization ON machines (organization_id) WHERE organization_id IS NOT NULL;

-- The public keys machines sign their assertions with, by RFC 7638
-- thumbprint, as PKIX DER.
CREATE TABLE machine_keys (
    machine_id   uuid        NOT NULL REFERENCES machines (id) ON DELETE CASCADE,
    id           text        NOT NULL,
    public_key   bytea       NOT NULL,
    name         text        NOT NULL,
    created_at   timestamptz NOT NULL,
    expires_at   timestamptz,
    last_used_at timestamptz,
    PRIMARY KEY (machine_id, id)
);

-- A machine's one-time enrollment code, kept by its SHA-256 digest.
CREATE TABLE machine_enrollments (
    machine_id uuid        PRIMARY KEY REFERENCES machines (id) ON DELETE CASCADE,
    digest     bytea       NOT NULL UNIQUE CHECK (octet_length(digest) = 32),
    expires_at timestamptz NOT NULL
);
CREATE INDEX machine_enrollments_expiry ON machine_enrollments (expires_at);

-- The IDs of the assertions machines traded for tokens, until they expire,
-- so that none is traded twice.
CREATE TABLE machine_assertions (
    machine_id uuid        NOT NULL REFERENCES machines (id) ON DELETE CASCADE,
    jti        text        NOT NULL,
    expires_at timestamptz NOT NULL,
    PRIMARY KEY (machine_id, jti)
);
CREATE INDEX machine_assertions_expiry ON machine_assertions (expires_at);

-- What happened to machines, for the app's backend to read.
CREATE TABLE machine_events (
    id         uuid        PRIMARY KEY,
    machine_id uuid        NOT NULL REFERENCES machines (id) ON DELETE CASCADE,
    kind       text        NOT NULL,
    at         timestamptz NOT NULL,
    ip         text        NOT NULL,
    user_agent text        NOT NULL
);
CREATE INDEX machine_events_machine ON machine_events (machine_id, id);
CREATE INDEX machine_events_age ON machine_events (at);

-- One-time tokens mailed to users. Only the SHA-256 digest is stored, and
-- a token is deleted when used. A change_email token carries the address it
-- moves the account to.
CREATE TABLE link_tokens (
    digest     bytea       PRIMARY KEY CHECK (octet_length(digest) = 32),
    user_id    uuid        NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    purpose    text        NOT NULL CHECK (purpose IN ('verify_email', 'reset_password', 'change_email')),
    new_email  text        NOT NULL DEFAULT '',
    expires_at timestamptz NOT NULL
);
CREATE INDEX link_tokens_user ON link_tokens (user_id, purpose);
CREATE INDEX link_tokens_expiry ON link_tokens (expires_at);

-- What happened to users' accounts, for them and the operator to read.
CREATE TABLE user_events (
    id         uuid        PRIMARY KEY,
    user_id    uuid        NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    kind       text        NOT NULL,
    at         timestamptz NOT NULL,
    ip         text        NOT NULL,
    user_agent text        NOT NULL
);
CREATE INDEX user_events_user ON user_events (user_id, id);
CREATE INDEX user_events_age ON user_events (at);

-- What operators did to apps, for operators to read. user_id is who did it;
-- null for the holder of the admin token, and once that user is deleted.
CREATE TABLE app_events (
    id         uuid        PRIMARY KEY,
    app_id     uuid        NOT NULL REFERENCES apps (id) ON DELETE CASCADE,
    kind       text        NOT NULL,
    user_id    uuid        REFERENCES users (id) ON DELETE SET NULL,
    at         timestamptz NOT NULL,
    ip         text        NOT NULL,
    user_agent text        NOT NULL,
    -- How the secret key ends that it is about, if it is about one.
    key_hint   text        NOT NULL DEFAULT ''
);
CREATE INDEX app_events_app ON app_events (app_id, id);
CREATE INDEX app_events_age ON app_events (at);
CREATE INDEX app_events_user ON app_events (user_id);

CREATE TABLE sessions (
    id               uuid        PRIMARY KEY,
    app_id           uuid        NOT NULL REFERENCES apps (id) ON DELETE CASCADE,
    user_id          uuid        NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    token_digest     bytea       NOT NULL CHECK (octet_length(token_digest) = 32),
    token_expires_at timestamptz NOT NULL,
    -- A session an app got with its secret key is refreshed with it too.
    confidential     boolean     NOT NULL DEFAULT false,
    -- A sign-on is a browser's single sign-on at ward's login page; other
    -- sessions say which one they were started from. No reference: they are
    -- still signed out together after the sign-on itself is gone.
    sign_on          boolean     NOT NULL DEFAULT false,
    sign_on_id       uuid,
    -- The organization the session's access tokens speak for, if any.
    organization_id  uuid        REFERENCES organizations (id) ON DELETE SET NULL,
    -- What the client told of its device when it signed in; empty for one
    -- that told nothing, such as a browser.
    device_id        text        NOT NULL DEFAULT '',
    platform         text        NOT NULL DEFAULT '',
    device_name      text        NOT NULL DEFAULT '',
    device_model     text        NOT NULL DEFAULT '',
    app_version      text        NOT NULL DEFAULT '',
    -- Where the session was last used from, as reported.
    ip               text        NOT NULL DEFAULT '',
    user_agent       text        NOT NULL DEFAULT '',
    last_used_at     timestamptz,
    created_at       timestamptz NOT NULL,
    -- When the user signed in, for a session that a browser's sign-on gave
    -- later without asking them.
    authenticated_at timestamptz,
    expires_at       timestamptz NOT NULL,
    ended_at         timestamptz,
    -- Why the session ended; empty while it is open.
    end_reason       text        NOT NULL DEFAULT ''
);
-- Deleting a user, or an app, deletes its users' sessions, ended ones too,
-- so the index by user covers every session and not only the open ones.
CREATE INDEX sessions_user ON sessions (user_id);
CREATE INDEX sessions_expiry ON sessions (expires_at);
-- Housekeeping ends the sessions whose refresh token expired.
CREATE INDEX sessions_open_expiry ON sessions (token_expires_at) WHERE ended_at IS NULL;
CREATE INDEX sessions_sign_on_id ON sessions (sign_on_id) WHERE sign_on_id IS NOT NULL;
CREATE INDEX sessions_organization_id ON sessions (organization_id) WHERE organization_id IS NOT NULL;

-- Every refresh token a session issued, current and replaced, so that the
-- reuse of a replaced token can end its session. Only digests are stored.
-- replaced_at is when a token stopped being current, so that one replaced
-- moments ago can still be exchanged within the reuse grace; NULL marks a
-- current token, and a session has several only after refreshes in the grace.
CREATE TABLE session_tokens (
    digest      bytea       PRIMARY KEY CHECK (octet_length(digest) = 32),
    session_id  uuid        NOT NULL REFERENCES sessions (id) ON DELETE CASCADE,
    replaced_at timestamptz
);
CREATE INDEX session_tokens_session ON session_tokens (session_id);

-- Where push notifications reach the devices of sessions: at most one token
-- of a provider for a session, and one session for a token in an app. Those of
-- an ended session are never read again and go when it is deleted.
CREATE TABLE push_tokens (
    session_id  uuid        NOT NULL REFERENCES sessions (id) ON DELETE CASCADE,
    provider    text        NOT NULL,
    app_id      uuid        NOT NULL,
    token       text        NOT NULL,
    environment text        NOT NULL,
    set_at      timestamptz NOT NULL,
    PRIMARY KEY (session_id, provider),
    UNIQUE (app_id, provider, token)
);

-- Authorization codes, kept by their digest until they expire.
CREATE TABLE auth_codes (
    digest         bytea       PRIMARY KEY,
    app_id         uuid        NOT NULL REFERENCES apps (id) ON DELETE CASCADE,
    user_id        uuid        NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    sign_on_id     uuid        NOT NULL REFERENCES sessions (id) ON DELETE CASCADE,
    redirect_uri   text        NOT NULL,
    code_challenge text        NOT NULL,
    nonce          text        NOT NULL,
    scopes         text        NOT NULL,
    auth_time      timestamptz NOT NULL,
    expires_at     timestamptz NOT NULL,
    used           boolean     NOT NULL DEFAULT false,
    -- The session the code is being traded for, stored before it is, so that
    -- a second use ends it.
    session_id     uuid
);
CREATE INDEX auth_codes_expires_at ON auth_codes (expires_at);

-- One-time codes awaiting their entry. Only a digest of each code is stored.
CREATE TABLE challenges (
    id         uuid        PRIMARY KEY,
    app_id     uuid        NOT NULL REFERENCES apps (id) ON DELETE CASCADE,
    -- The signed-in user who asked, or null for a sign-in.
    user_id    uuid        REFERENCES users (id) ON DELETE CASCADE,
    purpose    text        NOT NULL,
    kind       text        NOT NULL CHECK (kind IN ('email', 'phone')),
    value      text        NOT NULL,
    key        text        NOT NULL,
    digest     bytea       NOT NULL CHECK (octet_length(digest) = 32),
    attempts   integer     NOT NULL DEFAULT 0,
    expires_at timestamptz NOT NULL
);
CREATE INDEX challenges_app ON challenges (app_id);
CREATE INDEX challenges_user ON challenges (user_id);
CREATE INDEX challenges_expiry ON challenges (expires_at);

-- Second factors. Authenticator secrets are encrypted, and recovery codes
-- kept as digests.
CREATE TABLE totp_factors (
    user_id      uuid        PRIMARY KEY REFERENCES users (id) ON DELETE CASCADE,
    secret       bytea       NOT NULL,
    -- Null until the user proves their authenticator has the secret.
    confirmed_at timestamptz,
    last_step    bigint      NOT NULL DEFAULT 0,
    created_at   timestamptz NOT NULL
);

CREATE TABLE recovery_codes (
    user_id uuid  NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    digest  bytea NOT NULL CHECK (octet_length(digest) = 32),
    PRIMARY KEY (user_id, digest)
);

-- Sign-ins whose first factor was right and that wait for the second.
CREATE TABLE pending_sign_ins (
    id           uuid        PRIMARY KEY,
    app_id       uuid        NOT NULL REFERENCES apps (id) ON DELETE CASCADE,
    user_id      uuid        NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    password     bytea       NOT NULL CHECK (octet_length(password) = 32),
    device_id    text        NOT NULL,
    platform     text        NOT NULL,
    device_name  text        NOT NULL,
    device_model text        NOT NULL,
    app_version  text        NOT NULL,
    tries        integer     NOT NULL DEFAULT 0,
    expires_at   timestamptz NOT NULL
);
CREATE INDEX pending_sign_ins_user ON pending_sign_ins (user_id);
CREATE INDEX pending_sign_ins_expiry ON pending_sign_ins (expires_at);

CREATE TABLE passkeys (
    id            uuid        PRIMARY KEY,
    user_id       uuid        NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    rp_id         text        NOT NULL,
    credential_id bytea       NOT NULL,
    public_key    bytea       NOT NULL,
    sign_count    bigint      NOT NULL,
    name          text        NOT NULL,
    created_at    timestamptz NOT NULL,
    last_used_at  timestamptz,
    UNIQUE (rp_id, credential_id)
);
CREATE INDEX passkeys_user_id ON passkeys (user_id);

-- What devices are asked to sign, each answered once. user_id and session_id
-- are zero for a sign-in.
CREATE TABLE passkey_challenges (
    id         uuid        PRIMARY KEY,
    app_id     uuid        NOT NULL REFERENCES apps (id) ON DELETE CASCADE,
    user_id    uuid        NOT NULL,
    session_id uuid        NOT NULL,
    value      bytea       NOT NULL,
    expires_at timestamptz NOT NULL
);
CREATE INDEX passkey_challenges_expires_at ON passkey_challenges (expires_at);

-- The dove outbox stages emails in the transaction that requires them; a
-- relay sends them after commit. The statements of outbox.Schema(outbox.Postgres).
CREATE TABLE IF NOT EXISTS dove_outbox_lanes (lane INTEGER PRIMARY KEY, owner VARCHAR(64) NULL, expires BIGINT NOT NULL DEFAULT 0);
CREATE TABLE IF NOT EXISTS dove_outbox (seq BIGSERIAL PRIMARY KEY, lane INTEGER NOT NULL, key_hash CHAR(64) NOT NULL DEFAULT '', envelope BYTEA NOT NULL, sent BIGINT NULL, attempts INTEGER NOT NULL DEFAULT 0, retry_at BIGINT NOT NULL DEFAULT 0, last_error TEXT NULL, dead BIGINT NULL);
CREATE INDEX IF NOT EXISTS dove_outbox_unsent ON dove_outbox(lane,seq) WHERE sent IS NULL AND dead IS NULL;
CREATE INDEX IF NOT EXISTS dove_outbox_sent ON dove_outbox(sent);
CREATE TABLE IF NOT EXISTS dove_outbox_dedup (claim_key CHAR(64) PRIMARY KEY, owner VARCHAR(64) NOT NULL, done INTEGER NOT NULL, expires BIGINT NOT NULL);

-- The events ward publishes to NATS wait here, committed with the change they
-- tell of, until the relay publishes them. The statements of outbox.Schema
-- for the table event_outbox; nothing is staged unless nats.url is set.
CREATE TABLE IF NOT EXISTS event_outbox_lanes (lane INTEGER PRIMARY KEY, owner VARCHAR(64) NULL, expires BIGINT NOT NULL DEFAULT 0);
CREATE TABLE IF NOT EXISTS event_outbox (seq BIGSERIAL PRIMARY KEY, lane INTEGER NOT NULL, key_hash CHAR(64) NOT NULL DEFAULT '', envelope BYTEA NOT NULL, sent BIGINT NULL, attempts INTEGER NOT NULL DEFAULT 0, retry_at BIGINT NOT NULL DEFAULT 0, last_error TEXT NULL, dead BIGINT NULL);
CREATE INDEX IF NOT EXISTS event_outbox_unsent ON event_outbox(lane,seq) WHERE sent IS NULL AND dead IS NULL;
CREATE INDEX IF NOT EXISTS event_outbox_sent ON event_outbox(sent);
CREATE TABLE IF NOT EXISTS event_outbox_dedup (claim_key CHAR(64) PRIMARY KEY, owner VARCHAR(64) NOT NULL, done INTEGER NOT NULL, expires BIGINT NOT NULL);

-- Webhooks queued and sent by hail: the statements of hail.Schema("webhooks").
-- Each app is a tenant, named by its ID, and each user a key. Deleting an app
-- purges its webhooks, as there is no foreign key to do it.
CREATE TABLE IF NOT EXISTS webhooks (
	seq        BIGINT      GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
	id         TEXT        NOT NULL,
	tenant     TEXT        NOT NULL,
	order_key  TEXT        NULL,
	event_type TEXT        NOT NULL DEFAULT '',
	headers    JSONB       NOT NULL DEFAULT '{}',
	payload    BYTEA       NOT NULL,
	created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
	attempts   INTEGER     NOT NULL DEFAULT 0,
	due_at     TIMESTAMPTZ NOT NULL DEFAULT now(),
	last_error TEXT        NULL,
	-- A failed dead-letter write, retried without sending the event again.
	dead_letter_pending BOOLEAN NOT NULL DEFAULT false
);
CREATE INDEX IF NOT EXISTS webhooks_due ON webhooks (tenant, due_at, seq);
CREATE INDEX IF NOT EXISTS webhooks_key ON webhooks (tenant, order_key, seq);
CREATE TABLE IF NOT EXISTS webhooks_leases (
	tenant     TEXT        PRIMARY KEY,
	owner      TEXT        NOT NULL,
	expires_at TIMESTAMPTZ NOT NULL,
	strikes    INTEGER     NOT NULL DEFAULT 0
);

-- Text messages waiting to be handed to the SMS endpoint: the statements of
-- hail.Schema("text_messages").
CREATE TABLE IF NOT EXISTS text_messages (
	seq        BIGINT      GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
	id         TEXT        NOT NULL,
	tenant     TEXT        NOT NULL,
	order_key  TEXT        NULL,
	event_type TEXT        NOT NULL DEFAULT '',
	headers    JSONB       NOT NULL DEFAULT '{}',
	payload    BYTEA       NOT NULL,
	created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
	attempts   INTEGER     NOT NULL DEFAULT 0,
	due_at     TIMESTAMPTZ NOT NULL DEFAULT now(),
	last_error TEXT        NULL,
	-- A failed dead-letter write, retried without sending the event again.
	dead_letter_pending BOOLEAN NOT NULL DEFAULT false
);
CREATE INDEX IF NOT EXISTS text_messages_due ON text_messages (tenant, due_at, seq);
CREATE INDEX IF NOT EXISTS text_messages_key ON text_messages (tenant, order_key, seq);
CREATE TABLE IF NOT EXISTS text_messages_leases (
	tenant     TEXT        PRIMARY KEY,
	owner      TEXT        NOT NULL,
	expires_at TIMESTAMPTZ NOT NULL,
	strikes    INTEGER     NOT NULL DEFAULT 0
);

-- The per-account rate limits: the statement of resil's SQLCounterStore
-- Schema for the table rate_limits, a counter per limit, key and window. Keys
-- are SHA-256 digests, since they hold client addresses and email addresses.
CREATE TABLE IF NOT EXISTS rate_limits (
	counter_key TEXT PRIMARY KEY,
	total BIGINT NOT NULL,
	expires_ms BIGINT NOT NULL
);
