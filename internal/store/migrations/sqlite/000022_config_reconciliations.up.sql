-- Reconciliation history of config assignments (vision F1): one row per drift
-- check made by the Control Manager. body holds no item content and no
-- results; those are the results of the plan's Operations. plan_id is empty
-- for a refused check.
CREATE TABLE config_reconciliations (
    id TEXT PRIMARY KEY,
    workspace_id INTEGER NOT NULL REFERENCES workspaces(id),
    assignment_id TEXT NOT NULL REFERENCES config_assignments(id) ON DELETE CASCADE,
    started_at TEXT NOT NULL,
    body TEXT NOT NULL
);

CREATE INDEX config_reconciliations_assignment ON config_reconciliations (workspace_id, assignment_id, started_at);
