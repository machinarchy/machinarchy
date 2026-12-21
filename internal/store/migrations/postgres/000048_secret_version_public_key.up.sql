-- The public half of a key that Machinarchy generated (ADR-108), kept in the
-- clear beside the sealed private key so it can be shown again. Empty for every
-- version whose value a person uploaded. Neither column is secret.
ALTER TABLE secret_versions ADD COLUMN public_key TEXT NOT NULL DEFAULT '';
ALTER TABLE secret_versions ADD COLUMN fingerprint TEXT NOT NULL DEFAULT '';
