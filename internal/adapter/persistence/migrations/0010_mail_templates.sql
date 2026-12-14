-- The emails that apps word themselves, in place of ward's.
CREATE TABLE mail_templates (
    app_id uuid NOT NULL REFERENCES apps (id) ON DELETE CASCADE,
    name text NOT NULL,
    subject text NOT NULL,
    body text NOT NULL,
    PRIMARY KEY (app_id, name)
);
