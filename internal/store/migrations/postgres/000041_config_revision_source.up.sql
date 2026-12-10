-- Where the publisher says a revision came from (ADR-090), as JSON; empty for a
-- revision published without a source. The history table keeps it after the
-- Configuration is deleted.
ALTER TABLE configuration_revisions ADD COLUMN source TEXT NOT NULL DEFAULT '';
ALTER TABLE configuration_revision_history ADD COLUMN source TEXT NOT NULL DEFAULT '';
