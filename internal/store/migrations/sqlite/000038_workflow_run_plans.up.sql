-- The reviewed plans of a run's apply and health_check steps (ADR-088 §4).
-- check_at is when a waiting health_check step observes.
ALTER TABLE workflow_runs ADD COLUMN check_at TEXT NOT NULL DEFAULT '';

CREATE TABLE workflow_run_plans (
    run_id TEXT NOT NULL REFERENCES workflow_runs(id) ON DELETE CASCADE,
    step_id TEXT NOT NULL,
    applies INTEGER NOT NULL,
    assignment_id TEXT NOT NULL,
    assignment_version INTEGER NOT NULL,
    plan_id TEXT NOT NULL,
    plan_hash TEXT NOT NULL,
    changes TEXT NOT NULL,
    PRIMARY KEY (run_id, step_id)
);
CREATE INDEX workflow_run_plans_assignment ON workflow_run_plans(assignment_id);
