-- The organization that the user picked for a registered client's session, or
-- null for none, on its way there with the code. No reference: a code lasts a
-- minute, and a token says an organization only while the user is a member.
ALTER TABLE auth_codes ADD COLUMN organization_id uuid;
