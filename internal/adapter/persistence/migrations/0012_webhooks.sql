-- Where an app's backend hears of changes to its users, and the secret that
-- signs what is sent; both empty when there is no webhook.
ALTER TABLE apps ADD COLUMN webhook_url text NOT NULL DEFAULT '';
ALTER TABLE apps ADD COLUMN webhook_secret text NOT NULL DEFAULT '';

-- Webhooks not yet accepted, committed with the changes they tell of. Those
-- of one subject, a user, are sent in the order of seq.
CREATE TABLE webhooks (
    seq        bigint      GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    id         text        NOT NULL,
    app_id     uuid        NOT NULL REFERENCES apps (id) ON DELETE CASCADE,
    subject    text        NOT NULL,
    headers    jsonb       NOT NULL,
    body       bytea       NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    attempts   integer     NOT NULL DEFAULT 0,
    due_at     timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX webhooks_due ON webhooks (app_id, due_at, seq);
CREATE INDEX webhooks_subject ON webhooks (subject, seq);

-- Which ward is sending an app's webhooks, and until when. Each app's are
-- sent apart from the others', so that one backend's troubles hold up no one
-- else. A failing one's lease is left to run a little, which leaves it alone.
CREATE TABLE webhook_leases (
    app_id     uuid        PRIMARY KEY REFERENCES apps (id) ON DELETE CASCADE,
    owner      uuid        NOT NULL,
    expires_at timestamptz NOT NULL
);
