-- The OpenID Providers an app signs users in with, as a JSON array.
ALTER TABLE apps ADD COLUMN providers text NOT NULL DEFAULT '[]';

-- A provider's subject that signs in to an account of a pool.
CREATE TABLE identities (
    id         uuid        PRIMARY KEY,
    user_id    uuid        NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    pool_id    uuid        NOT NULL REFERENCES pools (id) ON DELETE CASCADE,
    provider   text        NOT NULL,
    issuer     text        NOT NULL,
    subject    text        NOT NULL,
    email      text        NOT NULL,
    created_at timestamptz NOT NULL,
    CONSTRAINT identities_subject UNIQUE (pool_id, issuer, subject)
);
CREATE INDEX identities_user ON identities (user_id);

-- Sign-ins with a provider under way, kept by the digest of the token that
-- the browser holds: first for the provider's answer, then, if it names no
-- account, for the one it is to be linked to.
CREATE TABLE identity_flows (
    digest     bytea       PRIMARY KEY,
    app_id     uuid        NOT NULL REFERENCES apps (id) ON DELETE CASCADE,
    provider   text        NOT NULL,
    query      text        NOT NULL,
    nonce      text        NOT NULL,
    verifier   text        NOT NULL,
    link_to    uuid        REFERENCES users (id) ON DELETE CASCADE,
    -- The identity that waits, as JSON, or null while ward waits for one.
    external   text,
    expires_at timestamptz NOT NULL
);
CREATE INDEX identity_flows_expires_at ON identity_flows (expires_at);
