-- The per-account rate limits, which every instance counts against. tat is
-- the time at which a key's budget is whole again; a row is of no further use
-- once it has passed.
CREATE TABLE rate_limits (
    key bytea       PRIMARY KEY,
    tat timestamptz NOT NULL
);
