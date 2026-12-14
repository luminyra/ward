-- Deleting a user, or an app, deletes its users' sessions, ended ones too,
-- so the index by user covers every session and not only the open ones.
DROP INDEX sessions_user;
CREATE INDEX sessions_user ON sessions (user_id);

-- The operator pages through one app's users in order of ID.
CREATE INDEX users_app_id ON users (app_id, id);
