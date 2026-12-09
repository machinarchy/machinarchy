-- Agent-local convergence (vision F4, ADR-080 §2). An enforce assignment may opt
-- in; local_interval_seconds and local_window_seconds are the re-apply cadence
-- and the validity of each signed catalog. 0 means not set (defaults apply).
ALTER TABLE config_assignments ADD COLUMN local_convergence INTEGER NOT NULL DEFAULT 0;
ALTER TABLE config_assignments ADD COLUMN local_interval_seconds INTEGER NOT NULL DEFAULT 0;
ALTER TABLE config_assignments ADD COLUMN local_window_seconds INTEGER NOT NULL DEFAULT 0;

-- The signed catalog last issued for one assignment on one Host. revision grows
-- with every issue, so the agent accepts a re-signed catalog; excluded lists
-- the item IDs left out because they refer to a secret (or need one that does).
CREATE TABLE config_catalogs (
    assignment_id TEXT NOT NULL REFERENCES config_assignments(id) ON DELETE CASCADE,
    host_id TEXT NOT NULL,
    workspace_id INTEGER NOT NULL REFERENCES workspaces(id),
    catalog_id TEXT NOT NULL,
    agent_id TEXT NOT NULL,
    assignment_version INTEGER NOT NULL,
    revision INTEGER NOT NULL,
    issued_at TEXT NOT NULL,
    expires_at TEXT NOT NULL,
    interval_seconds INTEGER NOT NULL,
    excluded_items TEXT NOT NULL,
    envelope TEXT NOT NULL,
    PRIMARY KEY (assignment_id, host_id)
);
CREATE INDEX config_catalogs_workspace ON config_catalogs(workspace_id, assignment_id);
