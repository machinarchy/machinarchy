-- Idempotency keys on a workflow start (ADR-072 §4). request is the start the key
-- stands for: the workflow, the hosts or target rule, the batches and the plan
-- IDs. It is not sealed, because the run holds the same in the clear. Both live as
-- long as the run.
ALTER TABLE workflow_runs ADD COLUMN idempotency_key TEXT NOT NULL DEFAULT '';
ALTER TABLE workflow_runs ADD COLUMN request TEXT NOT NULL DEFAULT '';
-- The user who created the run, not its actor: a resume changes the actor.
CREATE UNIQUE INDEX workflow_runs_idempotency_key ON workflow_runs (workspace_id, created_by_user_id, idempotency_key) WHERE idempotency_key <> '';
