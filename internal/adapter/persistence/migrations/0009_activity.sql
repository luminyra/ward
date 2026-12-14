-- Where each session was last used from, as reported.
ALTER TABLE sessions ADD COLUMN ip text NOT NULL DEFAULT '';
ALTER TABLE sessions ADD COLUMN user_agent text NOT NULL DEFAULT '';
ALTER TABLE sessions ADD COLUMN last_used_at timestamptz;

-- What happened to users' accounts, for them and the operator to read.
CREATE TABLE user_events (
    id uuid PRIMARY KEY,
    user_id uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    kind text NOT NULL,
    at timestamptz NOT NULL,
    ip text NOT NULL,
    user_agent text NOT NULL
);
CREATE INDEX user_events_user ON user_events (user_id, id);
CREATE INDEX user_events_age ON user_events (at);
