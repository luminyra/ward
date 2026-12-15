-- Retry failed dead-letter writes without sending the original event again.
ALTER TABLE webhooks ADD COLUMN IF NOT EXISTS dead_letter_pending BOOLEAN NOT NULL DEFAULT false;
ALTER TABLE text_messages ADD COLUMN IF NOT EXISTS dead_letter_pending BOOLEAN NOT NULL DEFAULT false;
