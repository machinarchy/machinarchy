-- The text of a configuration, and of the signed catalog made from it, is
-- sealed like a run template (roadmap: ADR on configuration files). The rows
-- that exist are sealed by a step in Go in the same transaction. The new names
-- keep a server of an earlier release from writing plain text.
DROP TRIGGER configuration_revisions_no_update ON configuration_revisions;
ALTER TABLE configuration_revisions RENAME COLUMN document TO document_sealed;
ALTER TABLE config_catalogs RENAME COLUMN envelope TO envelope_sealed;
-- Only the sealed text may be replaced, by a change of the key: a text that
-- was sealed for another row does not open.
CREATE TRIGGER configuration_revisions_no_update
    BEFORE UPDATE OF workspace_id, configuration_id, number, sha256, created_at, created_by, source, review ON configuration_revisions
    FOR EACH ROW EXECUTE FUNCTION configuration_revisions_immutable();
