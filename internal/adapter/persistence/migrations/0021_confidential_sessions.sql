-- A session an app got with its secret key is refreshed with it too.
ALTER TABLE sessions ADD COLUMN confidential boolean NOT NULL DEFAULT false;
