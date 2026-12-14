-- What the client told of its device when it signed in; empty for one that
-- told nothing, such as a browser.
ALTER TABLE sessions ADD COLUMN device_id text NOT NULL DEFAULT '';
ALTER TABLE sessions ADD COLUMN platform text NOT NULL DEFAULT '';
ALTER TABLE sessions ADD COLUMN device_name text NOT NULL DEFAULT '';
ALTER TABLE sessions ADD COLUMN device_model text NOT NULL DEFAULT '';
ALTER TABLE sessions ADD COLUMN app_version text NOT NULL DEFAULT '';

-- Where push notifications reach the session's device; empty when unset.
-- Ending a session clears it, and a token belongs to one session at a time.
ALTER TABLE sessions ADD COLUMN push_provider text NOT NULL DEFAULT '';
ALTER TABLE sessions ADD COLUMN push_token text NOT NULL DEFAULT '';
ALTER TABLE sessions ADD COLUMN push_environment text NOT NULL DEFAULT '';
ALTER TABLE sessions ADD COLUMN push_set_at timestamptz;
CREATE INDEX sessions_push_token ON sessions (app_id, push_token) WHERE push_token <> '';

-- Why a session ended; empty while it is open, and for sessions that ended
-- before the reason was kept.
ALTER TABLE sessions ADD COLUMN end_reason text NOT NULL DEFAULT '';

-- Housekeeping ends the sessions whose refresh token expired, and tells of
-- each. Those that expired before this migration end quietly here.
CREATE INDEX sessions_open_expiry ON sessions (token_expires_at) WHERE ended_at IS NULL;
UPDATE sessions SET ended_at = token_expires_at, end_reason = 'expired'
WHERE ended_at IS NULL AND token_expires_at <= now();

-- Each app's login policy: the conflict rule of each platform that has one,
-- as a JSON object such as {"ios": "replace"}, and at most how many
-- sessions a user may have open, zero for no limit.
ALTER TABLE apps ADD COLUMN platform_rules jsonb NOT NULL DEFAULT '{}';
ALTER TABLE apps ADD COLUMN max_sessions integer NOT NULL DEFAULT 0 CHECK (max_sessions >= 0);
