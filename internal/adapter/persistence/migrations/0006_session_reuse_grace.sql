-- When each refresh token stopped being current, so that a token replaced
-- moments ago can still be exchanged within the reuse grace. NULL marks a
-- current token; a session has several only after refreshes in the grace.
ALTER TABLE session_tokens ADD COLUMN replaced_at timestamptz;
-- Every token but a session's newest was replaced before this migration.
-- Its replacement time is unknown; the session's creation time is early
-- enough to leave it no grace.
UPDATE session_tokens t SET replaced_at = s.created_at
FROM sessions s
WHERE t.session_id = s.id AND t.digest <> s.token_digest;
