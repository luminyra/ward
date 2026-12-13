-- Clients name an app by its id.
CREATE TABLE apps (
    id uuid PRIMARY KEY,
    name text NOT NULL,
    -- App pages that emails link to; empty when unset.
    verify_email_url text NOT NULL DEFAULT '',
    reset_password_url text NOT NULL DEFAULT '',
    created_at timestamptz NOT NULL
);

-- Browser origins allowed to call ward for an app, normalized as
-- scheme://host[:port].
CREATE TABLE app_origins (
    app_id uuid NOT NULL REFERENCES apps (id) ON DELETE CASCADE,
    origin text NOT NULL,
    PRIMARY KEY (app_id, origin)
);
CREATE INDEX app_origins_origin ON app_origins (origin);

-- Backend credentials. Only the SHA-256 digest of each key is stored.
CREATE TABLE secret_keys (
    id uuid PRIMARY KEY,
    app_id uuid NOT NULL REFERENCES apps (id) ON DELETE CASCADE,
    digest bytea NOT NULL UNIQUE CHECK (octet_length(digest) = 32),
    hint text NOT NULL,
    created_at timestamptz NOT NULL,
    revoked_at timestamptz
);
CREATE INDEX secret_keys_app ON secret_keys (app_id, created_at);
