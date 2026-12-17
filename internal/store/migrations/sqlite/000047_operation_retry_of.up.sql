-- Which run a run retries, in the clear so the retries of a run can be listed.
-- The sealed spec holds the same ID (94.2) and the audit event records it.
-- Nothing points here: deleting the old run leaves the ID behind.
ALTER TABLE operations ADD COLUMN retry_of TEXT NOT NULL DEFAULT '';
CREATE INDEX operations_retry_of ON operations (workspace_id, retry_of) WHERE retry_of <> '';
