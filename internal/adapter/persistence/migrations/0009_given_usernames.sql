-- What the username starts with that ward gives an account made without one, the
-- same in every app of a pool. Empty gives none, as before.
ALTER TABLE apps ADD COLUMN given_username_prefix text NOT NULL DEFAULT '';
