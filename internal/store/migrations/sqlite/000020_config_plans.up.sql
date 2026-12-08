-- Requested plans of config assignments (ADR-078 §1). body holds no item
-- content and no results; the results are those of the plan's Operations.
CREATE TABLE config_plans (
    id TEXT PRIMARY KEY,
    workspace_id INTEGER NOT NULL REFERENCES workspaces(id),
    assignment_id TEXT NOT NULL REFERENCES config_assignments(id) ON DELETE CASCADE,
    body TEXT NOT NULL,
    created_at TEXT NOT NULL
);

CREATE INDEX config_plans_assignment ON config_plans (workspace_id, assignment_id);

CREATE TABLE config_plan_operations (
    plan_id TEXT NOT NULL REFERENCES config_plans(id) ON DELETE CASCADE,
    operation_id TEXT NOT NULL,
    PRIMARY KEY (plan_id, operation_id)
);
