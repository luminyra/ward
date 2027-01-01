-- What operators set of how users sign in. Zero, and {} for the rates, stand for
-- ward's configuration, or for its defaults where that says nothing.
--
-- These are the same in every app of a pool, whose users have one password and
-- one account in all of them: the least number of characters of a new
-- password, whether passwords known from data breaches are refused, once ward
-- has an API to check them with, and how often an account may be signed in to
-- and mailed, as a JSON object.
ALTER TABLE apps
    ADD COLUMN min_password_length integer NOT NULL DEFAULT 10 CHECK (min_password_length BETWEEN 8 AND 64),
    ADD COLUMN breach_check        boolean NOT NULL DEFAULT true,
    ADD COLUMN account_rates       text    NOT NULL DEFAULT '{}';

-- These are an app's own: how long its sessions last without a refresh and at
-- most, how its one-time codes work, how long a sign-in waits for another
-- device, all times in seconds, and how many texts it may cause in a window.
ALTER TABLE apps
    ADD COLUMN session_idle          bigint  NOT NULL DEFAULT 0 CHECK (session_idle >= 0),
    ADD COLUMN session_lifetime      bigint  NOT NULL DEFAULT 0 CHECK (session_lifetime >= session_idle),
    ADD COLUMN code_lifetime         integer NOT NULL DEFAULT 0 CHECK (code_lifetime >= 0),
    ADD COLUMN code_max_attempts     integer NOT NULL DEFAULT 0 CHECK (code_max_attempts >= 0),
    ADD COLUMN device_login_lifetime integer NOT NULL DEFAULT 0 CHECK (device_login_lifetime >= 0),
    ADD COLUMN text_rate_max         integer NOT NULL DEFAULT 0 CHECK (text_rate_max >= 0),
    ADD COLUMN text_rate_window      integer NOT NULL DEFAULT 0 CHECK (text_rate_window >= 0);
