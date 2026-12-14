-- The ways users of an app may sign in, comma-separated.
ALTER TABLE apps ADD COLUMN sign_in text NOT NULL DEFAULT 'password';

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
	last_error TEXT        NULL
);
CREATE INDEX IF NOT EXISTS text_messages_due ON text_messages (tenant, due_at, seq);
CREATE INDEX IF NOT EXISTS text_messages_key ON text_messages (tenant, order_key, seq);
CREATE TABLE IF NOT EXISTS text_messages_leases (
	tenant     TEXT        PRIMARY KEY,
	owner      TEXT        NOT NULL,
	expires_at TIMESTAMPTZ NOT NULL,
	strikes    INTEGER     NOT NULL DEFAULT 0
);
