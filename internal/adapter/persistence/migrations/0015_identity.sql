-- A pool holds the accounts of the apps that share them. Each app had users of
-- its own, so its pool takes the app's ID.
CREATE TABLE pools (
    id uuid PRIMARY KEY
);
INSERT INTO pools (id) SELECT id FROM apps;

ALTER TABLE apps ADD COLUMN pool_id uuid REFERENCES pools (id);
UPDATE apps SET pool_id = id;
ALTER TABLE apps ALTER COLUMN pool_id SET NOT NULL;
CREATE INDEX apps_pool ON apps (pool_id);
-- The kinds of identifier a new account may be made with, comma-separated.
ALTER TABLE apps ADD COLUMN sign_up text NOT NULL DEFAULT 'email';

ALTER TABLE users ADD COLUMN pool_id uuid REFERENCES pools (id);
UPDATE users SET pool_id = app_id;
ALTER TABLE users ALTER COLUMN pool_id SET NOT NULL;

-- What names an account. A user has at most one identifier of each kind, and
-- no two users of a pool have one with the same key, its value in lower case.
CREATE TABLE identifiers (
    user_id     uuid        NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    kind        text        NOT NULL CHECK (kind IN ('email', 'username', 'phone')),
    pool_id     uuid        NOT NULL,
    value       text        NOT NULL,
    key         text        NOT NULL,
    verified_at timestamptz,
    PRIMARY KEY (user_id, kind),
    CONSTRAINT identifiers_unique UNIQUE (pool_id, kind, key)
);
INSERT INTO identifiers (user_id, kind, pool_id, value, key, verified_at)
SELECT id, 'email', pool_id, email, lower(email), email_verified_at FROM users;

DROP INDEX users_app_email;
ALTER TABLE users DROP COLUMN app_id, DROP COLUMN email, DROP COLUMN email_verified_at;
CREATE INDEX users_pool ON users (pool_id, id);
