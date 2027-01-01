-- Why a disabled user is, as the operator wrote it, and when housekeeping
-- enables them again, if it does.
ALTER TABLE users ADD COLUMN disabled_reason text NOT NULL DEFAULT '';
ALTER TABLE users ADD COLUMN disabled_until timestamptz;
CREATE INDEX users_disabled_until ON users (disabled_until) WHERE disabled_until IS NOT NULL;

-- The reports of a user by others of an app that are open together, or were
-- settled together. settled_by is the operator's user; null for the holder of
-- the admin token, and once that user is deleted.
CREATE TABLE report_cases (
    id         uuid        PRIMARY KEY,
    app_id     uuid        NOT NULL REFERENCES apps (id) ON DELETE CASCADE,
    user_id    uuid        NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    opened_at  timestamptz NOT NULL,
    last_at    timestamptz NOT NULL,
    settled_at timestamptz,
    settled_by uuid        REFERENCES users (id) ON DELETE SET NULL,
    upheld     boolean     NOT NULL DEFAULT false,
    reason     text        NOT NULL DEFAULT ''
);
-- A user has one open case in an app.
CREATE UNIQUE INDEX report_cases_open ON report_cases (app_id, user_id) WHERE settled_at IS NULL;
CREATE INDEX report_cases_app ON report_cases (app_id, id);
CREATE INDEX report_cases_user ON report_cases (user_id);
CREATE INDEX report_cases_settled_by ON report_cases (settled_by) WHERE settled_by IS NOT NULL;
CREATE INDEX report_cases_age ON report_cases (settled_at) WHERE settled_at IS NOT NULL;

CREATE TABLE user_reports (
    id          uuid        PRIMARY KEY,
    case_id     uuid        NOT NULL REFERENCES report_cases (id) ON DELETE CASCADE,
    reporter_id uuid        NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    kind        text        NOT NULL,
    note        text        NOT NULL,
    created_at  timestamptz NOT NULL,
    UNIQUE (case_id, reporter_id)
);
CREATE INDEX user_reports_case ON user_reports (case_id, id);
CREATE INDEX user_reports_reporter ON user_reports (reporter_id);
