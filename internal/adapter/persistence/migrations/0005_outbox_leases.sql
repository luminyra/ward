-- The dove outbox relay leases a lane, publishes outside any transaction,
-- and retries failed messages with backoff before it gives them up as dead
-- letters, with indexes of its own for its queries. These are the
-- PostgreSQL statements dove's changelog gives to upgrade the tables of
-- 0004; together they match outbox.Schema(outbox.Postgres).
ALTER TABLE dove_outbox_lanes ADD COLUMN owner VARCHAR(64) NULL;
ALTER TABLE dove_outbox_lanes ADD COLUMN expires BIGINT NOT NULL DEFAULT 0;
ALTER TABLE dove_outbox ADD COLUMN key_hash CHAR(64) NOT NULL DEFAULT '';
ALTER TABLE dove_outbox ADD COLUMN attempts INTEGER NOT NULL DEFAULT 0;
ALTER TABLE dove_outbox ADD COLUMN retry_at BIGINT NOT NULL DEFAULT 0;
ALTER TABLE dove_outbox ADD COLUMN last_error TEXT NULL;
ALTER TABLE dove_outbox ADD COLUMN dead BIGINT NULL;
-- Lane -1 was the relay lock of outbox v0.1.0 and is no longer used.
DELETE FROM dove_outbox_lanes WHERE lane = -1;
-- The relay's own indexes replace dove_outbox_pending.
CREATE INDEX IF NOT EXISTS dove_outbox_unsent ON dove_outbox(lane,seq) WHERE sent IS NULL AND dead IS NULL;
CREATE INDEX IF NOT EXISTS dove_outbox_sent ON dove_outbox(sent);
DROP INDEX IF EXISTS dove_outbox_pending;
