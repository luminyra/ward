ALTER TABLE apps ADD COLUMN admission text NOT NULL DEFAULT 'open' CHECK (admission IN ('open', 'invite_only', 'closed'));
