-- What an API token is made for (ADR-128 §7): '' for everything that its role
-- allows, 'import' for nothing but imports.
ALTER TABLE api_tokens ADD COLUMN only_for TEXT NOT NULL DEFAULT '';
