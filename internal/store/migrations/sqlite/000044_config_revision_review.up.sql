-- Who the publisher says reviewed a revision (ADR-094), as JSON; empty for a
-- revision published without a review. The history table keeps it after the
-- Configuration is deleted.
ALTER TABLE configuration_revisions ADD COLUMN review TEXT NOT NULL DEFAULT '';
ALTER TABLE configuration_revision_history ADD COLUMN review TEXT NOT NULL DEFAULT '';
