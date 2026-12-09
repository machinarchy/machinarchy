-- Enforcement of config assignments in enforce mode (vision F2). One row per
-- handled drift check, and a count of applies per assignment version, Host and
-- item, which bounds enforcement. Neither holds item content or results.
CREATE TABLE config_enforcements (
    reconciliation_id TEXT PRIMARY KEY REFERENCES config_reconciliations(id) ON DELETE CASCADE,
    workspace_id INTEGER NOT NULL REFERENCES workspaces(id),
    assignment_id TEXT NOT NULL REFERENCES config_assignments(id) ON DELETE CASCADE,
    handled_at TEXT NOT NULL,
    outcome TEXT NOT NULL,
    message TEXT NOT NULL
);

CREATE INDEX config_enforcements_assignment ON config_enforcements (workspace_id, assignment_id);

CREATE TABLE config_enforcement_attempts (
    assignment_id TEXT NOT NULL REFERENCES config_assignments(id) ON DELETE CASCADE,
    host_id TEXT NOT NULL,
    item_id TEXT NOT NULL,
    workspace_id INTEGER NOT NULL REFERENCES workspaces(id),
    assignment_version INTEGER NOT NULL,
    attempts INTEGER NOT NULL,
    last_attempt_at TEXT NOT NULL,
    PRIMARY KEY (assignment_id, host_id, item_id)
);
