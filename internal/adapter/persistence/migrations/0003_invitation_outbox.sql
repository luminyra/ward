-- The invitations that new accounts redeemed wait here, committed with the
-- account, until Beacon confirms them. A row that Beacon refused stays, with
-- dead and last_error set. The statements of outbox.Schema for the table
-- invitation_outbox.
CREATE TABLE IF NOT EXISTS invitation_outbox_lanes (lane INTEGER PRIMARY KEY, owner VARCHAR(64) NULL, expires BIGINT NOT NULL DEFAULT 0);
CREATE TABLE IF NOT EXISTS invitation_outbox (seq BIGSERIAL PRIMARY KEY, lane INTEGER NOT NULL, key_hash CHAR(64) NOT NULL DEFAULT '', envelope BYTEA NOT NULL, sent BIGINT NULL, attempts INTEGER NOT NULL DEFAULT 0, retry_at BIGINT NOT NULL DEFAULT 0, last_error TEXT NULL, dead BIGINT NULL);
CREATE INDEX IF NOT EXISTS invitation_outbox_unsent ON invitation_outbox(lane,seq) WHERE sent IS NULL AND dead IS NULL;
CREATE INDEX IF NOT EXISTS invitation_outbox_sent ON invitation_outbox(sent);
CREATE TABLE IF NOT EXISTS invitation_outbox_dedup (claim_key CHAR(64) PRIMARY KEY, owner VARCHAR(64) NOT NULL, done INTEGER NOT NULL, expires BIGINT NOT NULL);
