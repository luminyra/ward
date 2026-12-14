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
