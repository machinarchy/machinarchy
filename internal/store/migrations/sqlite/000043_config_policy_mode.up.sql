-- Whether a Config Policy revision only reports or also stops a change
-- (ADR-092 §1). Every revision that exists at upgrade only reports.
ALTER TABLE config_policy_revisions ADD COLUMN mode TEXT NOT NULL DEFAULT 'report' CHECK (mode IN ('report', 'enforce'));
-- What enforcing revisions decided about Hosts about to be changed (ADR-092
-- §5). It has no reference to the assignment, so that it outlives it.
CREATE TABLE config_policy_decisions (
    id TEXT PRIMARY KEY,
    workspace_id INTEGER NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    assignment_id TEXT NOT NULL,
    digest TEXT NOT NULL,
    body TEXT NOT NULL,
    created_at TEXT NOT NULL,
    UNIQUE (workspace_id, assignment_id, digest)
);
CREATE INDEX idx_config_policy_decisions_assignment ON config_policy_decisions(workspace_id, assignment_id, created_at);
