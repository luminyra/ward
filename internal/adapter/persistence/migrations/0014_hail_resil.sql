-- Webhooks are now queued and sent by github.com/luminyra/hail, and the
-- per-account rate limits counted by the SharedLimiter of
-- github.com/luminyra/resil. Their old tables go, with whatever they held:
-- webhooks not yet sent are not sent, and every account starts with its whole
-- budget. The apps' webhook_url and webhook_secret stay.
DROP TABLE webhook_leases;
DROP TABLE webhooks;
DROP TABLE rate_limits;

-- The statements of hail.Schema("webhooks"). Each app is a tenant, named by
-- its ID, and each user a key. Deleting an app purges its webhooks, as there
-- is no foreign key to do it.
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
	last_error TEXT        NULL
);
CREATE INDEX IF NOT EXISTS webhooks_due ON webhooks (tenant, due_at, seq);
CREATE INDEX IF NOT EXISTS webhooks_key ON webhooks (tenant, order_key, seq);
CREATE TABLE IF NOT EXISTS webhooks_leases (
	tenant     TEXT        PRIMARY KEY,
	owner      TEXT        NOT NULL,
	expires_at TIMESTAMPTZ NOT NULL,
	strikes    INTEGER     NOT NULL DEFAULT 0
);

-- The statement of resil's SQLCounterStore Schema for the table rate_limits:
-- a counter per limit, key and window. Keys are SHA-256 digests, since they
-- hold client addresses and email addresses.
CREATE TABLE IF NOT EXISTS rate_limits (
	counter_key TEXT PRIMARY KEY,
	total BIGINT NOT NULL,
	expires_ms BIGINT NOT NULL
);
