-- Finished work is deleted after a set age (ADR-119).

-- What a drift check found, written once it ended: 'clean', 'found' or
-- 'refused'. An empty finding is a check that still runs, or one that ended
-- before this column existed; retention treats the latter as 'found'.
ALTER TABLE config_reconciliations ADD COLUMN finding TEXT NOT NULL DEFAULT '';
ALTER TABLE config_reconciliations ADD COLUMN plan_id TEXT NOT NULL DEFAULT '';
ALTER TABLE config_reconciliations ADD COLUMN ended_at TEXT NOT NULL DEFAULT '';
UPDATE config_reconciliations SET plan_id = COALESCE(json_extract(body, '$.planId'), '');
UPDATE config_reconciliations SET finding = 'refused', ended_at = started_at WHERE json_extract(body, '$.outcome') = 'refused';

CREATE INDEX config_reconciliations_quiet ON config_reconciliations (ended_at, id) WHERE finding IN ('clean', 'refused');
CREATE INDEX config_reconciliations_unsettled ON config_reconciliations (workspace_id, started_at, id) WHERE finding = '';
CREATE INDEX config_reconciliations_plan ON config_reconciliations (plan_id) WHERE plan_id <> '';

-- Work by its age, oldest first.
CREATE INDEX idx_operations_finished ON operations (finished_at, id) WHERE finished_at IS NOT NULL;
CREATE INDEX config_plans_created ON config_plans (created_at, id);
CREATE INDEX config_plan_history_created ON config_plan_history (created_at, id);
CREATE INDEX workflow_runs_ended ON workflow_runs (updated_at, id) WHERE state IN ('completed', 'aborted');

-- What belongs to a rollout or a workflow run, and which runs use a plan.
CREATE INDEX idx_operations_owner ON operations (owner_id, owner_kind) WHERE owner_id <> '';
CREATE INDEX workflow_run_plans_plan ON workflow_run_plans (plan_id);

-- Defaults that hold for new databases only. A database is new when nobody
-- was ever added to it.
CREATE TABLE database_defaults (
    name TEXT PRIMARY KEY,
    value TEXT NOT NULL
);
INSERT INTO database_defaults (name, value)
    SELECT 'run_output_retention', '720h' WHERE NOT EXISTS (SELECT 1 FROM users);
