-- Workflow runs (ADR-088 §4, §8). A run keeps no arguments: they stay in the
-- sealed workflow version and in the sealed Operations of its steps.
CREATE TABLE workflow_runs (
    id TEXT PRIMARY KEY,
    workspace_id INTEGER NOT NULL,
    workflow_id TEXT NOT NULL,
    workflow_version INTEGER NOT NULL,
    document_sha256 TEXT NOT NULL,
    state TEXT NOT NULL,
    reason TEXT NOT NULL,
    batch_size INTEGER NOT NULL CHECK (batch_size > 0),
    failure_threshold INTEGER NOT NULL CHECK (failure_threshold > 0),
    targets TEXT NOT NULL,
    batch INTEGER NOT NULL,
    step INTEGER NOT NULL,
    failures INTEGER NOT NULL,
    total_failures INTEGER NOT NULL,
    actor_user_id INTEGER NOT NULL,
    actor_token_id INTEGER NOT NULL,
    confirmed_environments TEXT NOT NULL,
    approval TEXT NOT NULL,
    step_approvals TEXT NOT NULL,
    created_by_user_id INTEGER NOT NULL,
    created_at TEXT NOT NULL,
    updated_at TEXT NOT NULL,
    expires_at TEXT NOT NULL,
    revision INTEGER NOT NULL CHECK (revision > 0),
    FOREIGN KEY (workspace_id, workflow_id) REFERENCES workflows(workspace_id, id)
);
CREATE INDEX workflow_runs_state ON workflow_runs(state);

CREATE TABLE workflow_run_hosts (
    run_id TEXT NOT NULL REFERENCES workflow_runs(id) ON DELETE CASCADE,
    position INTEGER NOT NULL,
    host_id TEXT NOT NULL,
    batch INTEGER NOT NULL,
    target TEXT NOT NULL,
    state TEXT NOT NULL,
    error_class TEXT NOT NULL,
    PRIMARY KEY (run_id, position),
    UNIQUE (run_id, host_id)
);

-- The key lets a step start only once on a Host.
CREATE TABLE workflow_run_results (
    run_id TEXT NOT NULL REFERENCES workflow_runs(id) ON DELETE CASCADE,
    step INTEGER NOT NULL,
    host_id TEXT NOT NULL,
    step_id TEXT NOT NULL,
    state TEXT NOT NULL,
    error_class TEXT NOT NULL,
    operation_id TEXT NOT NULL,
    started_at TEXT NOT NULL,
    due_at TEXT NOT NULL,
    finished_at TEXT NOT NULL,
    PRIMARY KEY (run_id, step, host_id)
);

-- A Host takes part in at most one unfinished run; its row goes when the run ends.
CREATE TABLE workflow_run_claims (
    host_id TEXT PRIMARY KEY,
    run_id TEXT NOT NULL REFERENCES workflow_runs(id) ON DELETE CASCADE
);
