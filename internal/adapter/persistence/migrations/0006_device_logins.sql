-- Whether users may sign in to the app on a device by approving it on another.
ALTER TABLE apps ADD COLUMN device_login boolean NOT NULL DEFAULT false;

-- Sign-ins that wait on one device until their user approves them on another,
-- for a few minutes. Only digests of the code, the waiting device's secret and
-- the completion are stored.
CREATE TABLE device_logins (
    id           uuid        PRIMARY KEY,
    app_id       uuid        NOT NULL REFERENCES apps (id) ON DELETE CASCADE,
    method       text        NOT NULL CHECK (method IN ('scan', 'browser')),
    state        text        NOT NULL CHECK (state IN ('waiting', 'claimed', 'approved', 'signed_in', 'refused', 'cancelled')),
    code         bytea       NOT NULL UNIQUE CHECK (octet_length(code) = 32),
    secret       bytea       NOT NULL UNIQUE CHECK (octet_length(secret) = 32),
    -- The waiting device, and where it asked from.
    device_id    text        NOT NULL,
    platform     text        NOT NULL,
    device_name  text        NOT NULL,
    device_model text        NOT NULL,
    app_version  text        NOT NULL,
    ip           text        NOT NULL,
    user_agent   text        NOT NULL,
    -- Who claimed it, and the session that approved it, which must still be
    -- open when the device signs in.
    user_id      uuid        REFERENCES users (id) ON DELETE CASCADE,
    session_id   uuid,
    completion   bytea       CHECK (octet_length(completion) = 32),
    -- The number that the device shows, and those to choose from,
    -- comma-separated. Zero and empty with the browser method.
    number       integer     NOT NULL,
    numbers      text        NOT NULL,
    created_at   timestamptz NOT NULL,
    expires_at   timestamptz NOT NULL
);
CREATE INDEX device_logins_app ON device_logins (app_id);
CREATE INDEX device_logins_user ON device_logins (user_id);
CREATE INDEX device_logins_expiry ON device_logins (expires_at);
