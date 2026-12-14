-- The page that confirms a new email address; empty turns changing it off.
ALTER TABLE apps ADD COLUMN change_email_url text NOT NULL DEFAULT '';

-- A change_email token carries the address it moves the account to.
ALTER TABLE link_tokens ADD COLUMN new_email text NOT NULL DEFAULT '';
ALTER TABLE link_tokens DROP CONSTRAINT link_tokens_purpose_check;
ALTER TABLE link_tokens ADD CONSTRAINT link_tokens_purpose_check
    CHECK (purpose IN ('verify_email', 'reset_password', 'change_email'));
