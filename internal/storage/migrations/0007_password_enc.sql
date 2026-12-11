-- The password encrypted with the server's key (AES-256-GCM), for login
-- proofs that need it, such as gstats' \authp\ by profile ID
-- (docs/services/accounts.md#passwords). NULL until the password is seen.
ALTER TABLE users ADD COLUMN password_enc bytea;
