-- An app may have several webhooks, each with its URL, its secrets, the
-- event types it takes and a switch, rather than one URL on the app.
CREATE TABLE app_webhooks (
    id                         uuid        PRIMARY KEY,
    app_id                     uuid        NOT NULL REFERENCES apps (id) ON DELETE CASCADE,
    url                        text        NOT NULL,
    -- The patterns of the types it takes, space-separated; empty takes all.
    event_types                text        NOT NULL DEFAULT '',
    description                text        NOT NULL DEFAULT '',
    disabled                   boolean     NOT NULL DEFAULT false,
    -- The whsec_ secret that signs, and the one it replaced, which also
    -- signs until previous_secret_expires_at.
    secret                     text        NOT NULL,
    previous_secret            text        NOT NULL DEFAULT '',
    previous_secret_expires_at timestamptz NULL,
    created_at                 timestamptz NOT NULL,
    updated_at                 timestamptz NOT NULL
);
CREATE INDEX app_webhooks_app ON app_webhooks (app_id, id);

-- An app's one webhook becomes its first, with the app's ID, which is the
-- tenant of what is queued for it: those webhooks still go out, signed with
-- the same secret.
INSERT INTO app_webhooks (id, app_id, url, secret, created_at, updated_at)
SELECT id, id, webhook_url, webhook_secret, now(), now() FROM apps WHERE webhook_url <> '';
ALTER TABLE apps DROP COLUMN webhook_url;
ALTER TABLE apps DROP COLUMN webhook_secret;

-- The events ward publishes to NATS wait here, committed with the change they
-- tell of, until the relay publishes them. The statements of
-- outbox.Schema for the table event_outbox; nothing is staged unless nats.url
-- is set.
CREATE TABLE IF NOT EXISTS event_outbox_lanes (lane INTEGER PRIMARY KEY, owner VARCHAR(64) NULL, expires BIGINT NOT NULL DEFAULT 0);
CREATE TABLE IF NOT EXISTS event_outbox (seq BIGSERIAL PRIMARY KEY, lane INTEGER NOT NULL, key_hash CHAR(64) NOT NULL DEFAULT '', envelope BYTEA NOT NULL, sent BIGINT NULL, attempts INTEGER NOT NULL DEFAULT 0, retry_at BIGINT NOT NULL DEFAULT 0, last_error TEXT NULL, dead BIGINT NULL);
CREATE INDEX IF NOT EXISTS event_outbox_unsent ON event_outbox(lane,seq) WHERE sent IS NULL AND dead IS NULL;
CREATE INDEX IF NOT EXISTS event_outbox_sent ON event_outbox(sent);
CREATE TABLE IF NOT EXISTS event_outbox_dedup (claim_key CHAR(64) PRIMARY KEY, owner VARCHAR(64) NOT NULL, done INTEGER NOT NULL, expires BIGINT NOT NULL);
