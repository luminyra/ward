-- An app takes passkeys of one domain, from origins it names or by default.
ALTER TABLE apps ADD COLUMN passkey_rp_id text NOT NULL DEFAULT '';
ALTER TABLE apps ADD COLUMN passkey_origins text NOT NULL DEFAULT '';

CREATE TABLE passkeys (
    id            uuid PRIMARY KEY,
    user_id       uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    rp_id         text NOT NULL,
    credential_id bytea NOT NULL,
    public_key    bytea NOT NULL,
    sign_count    bigint NOT NULL,
    name          text NOT NULL,
    created_at    timestamptz NOT NULL,
    last_used_at  timestamptz,
    UNIQUE (rp_id, credential_id)
);
CREATE INDEX passkeys_user_id ON passkeys (user_id);

-- What devices are asked to sign, each answered once. user_id and session_id
-- are zero for a sign-in.
CREATE TABLE passkey_challenges (
    id         uuid PRIMARY KEY,
    app_id     uuid NOT NULL REFERENCES apps (id) ON DELETE CASCADE,
    user_id    uuid NOT NULL,
    session_id uuid NOT NULL,
    value      bytea NOT NULL,
    expires_at timestamptz NOT NULL
);
CREATE INDEX passkey_challenges_expires_at ON passkey_challenges (expires_at);
