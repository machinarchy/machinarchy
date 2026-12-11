-- Secrets belong to a workspace. Existing rows move to the default one; their
-- ciphertext keeps its AAD version and does not bind the workspace until a key
-- rewrap upgrades it to version 3.
ALTER TABLE secret_metadata ADD COLUMN workspace_id INTEGER NOT NULL DEFAULT 1;
ALTER TABLE secret_versions ADD COLUMN workspace_id INTEGER NOT NULL DEFAULT 1;
