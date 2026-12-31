-- How the users of a pool may choose usernames, the same in each of its apps:
-- the least time between two changes by the user and how long a username is
-- held once its owner left it, both in seconds, and the names nobody can
-- choose, in lower case and comma-separated. The defaults limit nothing.
ALTER TABLE apps
    ADD COLUMN username_change_interval bigint NOT NULL DEFAULT 0 CHECK (username_change_interval >= 0),
    ADD COLUMN username_hold            bigint NOT NULL DEFAULT 0 CHECK (username_hold >= 0),
    ADD COLUMN reserved_usernames       text   NOT NULL DEFAULT '';

-- When the user last chose their username themselves. NULL without one, for one
-- that the operator or ward gave them, and for those chosen before this column.
ALTER TABLE users ADD COLUMN username_chosen_at timestamptz;

-- The usernames that users left, by changing them or by being deleted, while
-- the pool held them. user_id is who left it and may have it again; the user may
-- be gone, so it refers to nothing.
CREATE TABLE username_holds (
    pool_id uuid        NOT NULL REFERENCES pools (id) ON DELETE CASCADE,
    key     text        NOT NULL,
    user_id uuid        NOT NULL,
    left_at timestamptz NOT NULL,
    PRIMARY KEY (pool_id, key)
);
