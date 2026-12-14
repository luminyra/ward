-- Where ward's login page may send a browser back to, space-separated.
ALTER TABLE apps ADD COLUMN redirect_uris text NOT NULL DEFAULT '';
ALTER TABLE apps ADD COLUMN post_logout_redirect_uris text NOT NULL DEFAULT '';

-- A sign-on is a browser's single sign-on at ward's login page; other
-- sessions say which one they were started from. No reference: they are still
-- signed out together after the sign-on itself is gone.
ALTER TABLE sessions ADD COLUMN sign_on boolean NOT NULL DEFAULT false;
ALTER TABLE sessions ADD COLUMN sign_on_id uuid;
CREATE INDEX sessions_sign_on_id ON sessions (sign_on_id) WHERE sign_on_id IS NOT NULL;

-- Authorization codes, kept by their digest until they expire.
CREATE TABLE auth_codes (
    digest         bytea       PRIMARY KEY,
    app_id         uuid        NOT NULL REFERENCES apps (id) ON DELETE CASCADE,
    user_id        uuid        NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    sign_on_id     uuid        NOT NULL REFERENCES sessions (id) ON DELETE CASCADE,
    redirect_uri   text        NOT NULL,
    code_challenge text        NOT NULL,
    nonce          text        NOT NULL,
    scopes         text        NOT NULL,
    auth_time      timestamptz NOT NULL,
    expires_at     timestamptz NOT NULL,
    used           boolean     NOT NULL DEFAULT false,
    -- The session the code is being traded for, stored before it is, so that
    -- a second use ends it.
    session_id     uuid
);
CREATE INDEX auth_codes_expires_at ON auth_codes (expires_at);
