-- Lists and searches that run often walk an index instead of the whole history
-- (145.29).

-- Lists of plans, rollouts and workflow runs, newest first, a page at a time.
-- The first index only held (workspace_id, assignment_id).
DROP INDEX config_plans_assignment;
CREATE INDEX config_plans_assignment ON config_plans (workspace_id, assignment_id, created_at, id);
CREATE INDEX config_plans_workspace ON config_plans (workspace_id, created_at, id);
CREATE INDEX config_rollouts_workspace ON config_rollouts (workspace_id, created_at, id);
CREATE INDEX config_rollouts_state ON config_rollouts (workspace_id, state, created_at, id);
CREATE INDEX workflow_runs_workflow ON workflow_runs (workspace_id, workflow_id, created_at, id);

-- What still runs. state is in the first two so that SQLite, which has no
-- statistics here, prefers them to a larger index.
CREATE INDEX config_rollouts_open ON config_rollouts (id, state) WHERE state NOT IN ('completed', 'aborted');
CREATE INDEX workflow_runs_open ON workflow_runs (id, state) WHERE state NOT IN ('completed', 'aborted');
CREATE INDEX config_rollout_hosts_released ON config_rollout_hosts (rollout_id) WHERE state = 'released';
CREATE INDEX workflow_run_results_running ON workflow_run_results (run_id) WHERE state = 'running';

-- Audit events of one target, and those that name a config plan. The details
-- are JSON this server wrote. The expression is the one the search uses.
CREATE INDEX idx_audit_events_target ON audit_events (workspace_id, target_type, target_id, id);
CREATE INDEX idx_audit_events_plan ON audit_events (workspace_id, (substring(details from '"plan_id":"([^"]*)"')), target_type, target_id, id)
    WHERE substring(details from '"plan_id":"([^"]*)"') IS NOT NULL;
