-- Runs an agent made on its own from a catalog (vision F4, ADR-080 §2). The
-- agent repeats a result until it is acknowledged, so (agent_id, operation_id)
-- stores it once. items holds item IDs, statuses and error classes only. The
-- newest runs of each assignment and Host are kept.
CREATE TABLE config_local_runs (
    agent_id TEXT NOT NULL,
    operation_id TEXT NOT NULL,
    workspace_id INTEGER NOT NULL REFERENCES workspaces(id),
    assignment_id TEXT NOT NULL REFERENCES config_assignments(id) ON DELETE CASCADE,
    host_id TEXT NOT NULL,
    catalog_revision INTEGER NOT NULL,
    status TEXT NOT NULL,
    code TEXT NOT NULL,
    items TEXT NOT NULL,
    dropped_results INTEGER NOT NULL,
    catalog_suspended INTEGER NOT NULL,
    completed_at TEXT NOT NULL,
    received_at TEXT NOT NULL,
    PRIMARY KEY (agent_id, operation_id)
);
CREATE INDEX config_local_runs_assignment ON config_local_runs(workspace_id, assignment_id, host_id, completed_at);
CREATE INDEX config_catalogs_catalog ON config_catalogs(catalog_id, agent_id);
