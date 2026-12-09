-- Batched rollouts of a config apply (ADR-085). Batches, settings and each
-- Host's planned items are fixed at creation; item content is not stored.
CREATE TABLE config_rollouts (
    id TEXT PRIMARY KEY,
    workspace_id INTEGER NOT NULL REFERENCES workspaces(id),
    assignment_id TEXT NOT NULL REFERENCES config_assignments(id) ON DELETE CASCADE,
    plan_id TEXT NOT NULL REFERENCES config_plans(id) ON DELETE CASCADE,
    state TEXT NOT NULL,
    reason TEXT NOT NULL,
    batch_size INTEGER NOT NULL,
    failure_threshold INTEGER NOT NULL,
    released_batch INTEGER NOT NULL,
    failures INTEGER NOT NULL,
    total_failures INTEGER NOT NULL,
    actor_user_id INTEGER NOT NULL,
    actor_token_id INTEGER NOT NULL,
    confirmed_environments TEXT NOT NULL,
    approval TEXT NOT NULL,
    created_at TEXT NOT NULL,
    updated_at TEXT NOT NULL,
    expires_at TEXT NOT NULL,
    version INTEGER NOT NULL
);
-- An assignment has at most one unfinished rollout.
CREATE UNIQUE INDEX config_rollouts_active ON config_rollouts (assignment_id)
    WHERE state NOT IN ('completed', 'aborted');
CREATE INDEX config_rollouts_plan ON config_rollouts (plan_id);

CREATE TABLE config_rollout_hosts (
    rollout_id TEXT NOT NULL REFERENCES config_rollouts(id) ON DELETE CASCADE,
    position INTEGER NOT NULL,
    host_id TEXT NOT NULL,
    batch INTEGER NOT NULL,
    target TEXT NOT NULL,
    items TEXT NOT NULL,
    state TEXT NOT NULL,
    error_class TEXT NOT NULL,
    operation_id TEXT NOT NULL,
    PRIMARY KEY (rollout_id, position),
    UNIQUE (rollout_id, host_id)
);
