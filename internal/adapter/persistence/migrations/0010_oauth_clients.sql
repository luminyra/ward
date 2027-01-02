-- Programs that registered themselves to sign users in to a configured
-- resource, such as MCP clients. Anyone may register, so their names are only
-- what they say, and those that nobody allowed anything go after a week.
CREATE TABLE oauth_clients (
    id            uuid        PRIMARY KEY,
    name          text        NOT NULL,
    -- Space-separated.
    redirect_uris text        NOT NULL,
    created_at    timestamptz NOT NULL,
    -- When a user last allowed it something; null while nobody has.
    used_at       timestamptz
);
CREATE INDEX oauth_clients_unused ON oauth_clients (created_at) WHERE used_at IS NULL;

-- The registered client that a code was sent to, or a session given to, and the
-- resource it asked for. Null and empty for an app's own. No reference: a
-- session goes on without the registration, until it is to be refreshed.
ALTER TABLE auth_codes
    ADD COLUMN client_id uuid,
    ADD COLUMN resource  text NOT NULL DEFAULT '';
ALTER TABLE sessions
    ADD COLUMN client_id uuid,
    ADD COLUMN resource  text NOT NULL DEFAULT '';
CREATE INDEX sessions_client_id ON sessions (client_id) WHERE client_id IS NOT NULL;
