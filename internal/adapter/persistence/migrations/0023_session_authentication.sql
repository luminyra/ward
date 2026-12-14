-- When the user of a session signed in, for one that a browser's sign-on gave
-- later without asking them.
ALTER TABLE sessions ADD COLUMN authenticated_at timestamptz;
