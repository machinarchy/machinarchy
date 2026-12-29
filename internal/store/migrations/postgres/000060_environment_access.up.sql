-- The access entry that a new host of an environment gets when an import names
-- none (ADR-128 §7). Entries are never deleted from their table, only marked.
ALTER TABLE environments ADD COLUMN access_profile_id TEXT REFERENCES access_profiles(id);
