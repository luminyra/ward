-- Organizations group the users of a pool. Roles are words an app chooses,
-- space-separated.
CREATE TABLE organizations (
    id         uuid        PRIMARY KEY,
    pool_id    uuid        NOT NULL REFERENCES pools (id) ON DELETE CASCADE,
    name       text        NOT NULL,
    created_at timestamptz NOT NULL
);
CREATE INDEX organizations_pool ON organizations (pool_id, id);

CREATE TABLE organization_members (
    organization_id uuid        NOT NULL REFERENCES organizations (id) ON DELETE CASCADE,
    user_id         uuid        NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    roles           text        NOT NULL,
    joined_at       timestamptz NOT NULL,
    PRIMARY KEY (organization_id, user_id)
);
CREATE INDEX organization_members_user ON organization_members (user_id);

CREATE TABLE app_roles (
    app_id  uuid NOT NULL REFERENCES apps (id) ON DELETE CASCADE,
    user_id uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    roles   text NOT NULL,
    PRIMARY KEY (app_id, user_id)
);
CREATE INDEX app_roles_user ON app_roles (user_id);

-- The organization a session's access tokens speak for, if any.
ALTER TABLE sessions ADD COLUMN organization_id uuid REFERENCES organizations (id) ON DELETE SET NULL;
CREATE INDEX sessions_organization_id ON sessions (organization_id) WHERE organization_id IS NOT NULL;
