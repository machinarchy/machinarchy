-- Maintenance windows and suppression of enforcement (vision F3). A pause stops
-- the Control Manager from applying drift of one assignment (or of one Host of
-- it, for a suppression) between starts_at and ends_at; drift is still checked
-- and reported. kind is 'window' (set ahead, at most 7 days) or 'suppression'
-- (starts when set, at most 30 days). An empty host_id means the whole assignment.
CREATE TABLE config_enforcement_pauses (
    id TEXT PRIMARY KEY,
    assignment_id TEXT NOT NULL REFERENCES config_assignments(id) ON DELETE CASCADE,
    workspace_id INTEGER NOT NULL REFERENCES workspaces(id),
    kind TEXT NOT NULL,
    host_id TEXT NOT NULL,
    starts_at TEXT NOT NULL,
    ends_at TEXT NOT NULL,
    reason TEXT NOT NULL,
    created_by INTEGER NOT NULL,
    created_by_token INTEGER NOT NULL,
    created_at TEXT NOT NULL
);
CREATE INDEX config_enforcement_pauses_assignment ON config_enforcement_pauses(workspace_id, assignment_id);
