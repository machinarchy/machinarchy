-- Approval step for broad or destructive runs (ADR-066). A run that needs a
-- second person's approval is stored in state PendingApproval; the worker only
-- ever looks at Queued, so it cannot start before an approval.
--
-- SQLite cannot change a CHECK constraint in place, so operations is rebuilt.
-- Dropping it would cascade-delete its children, so their rows are copied to
-- temporary tables first and put back afterwards, in this one transaction.
CREATE TEMP TABLE keep_operations AS SELECT * FROM operations;
CREATE TEMP TABLE keep_operation_targets AS SELECT * FROM operation_targets;
CREATE TEMP TABLE keep_operation_agent_commands AS SELECT * FROM operation_agent_commands;

DROP TABLE operations;

CREATE TABLE operations (
    id TEXT PRIMARY KEY,
    workspace_id INTEGER NOT NULL REFERENCES workspaces(id),
    kind TEXT NOT NULL CHECK (kind IN ('Run', 'Capability')),
    state TEXT NOT NULL CHECK (state IN ('PendingApproval', 'Queued', 'Running', 'CancelRequested', 'Succeeded', 'PartiallySucceeded', 'Failed', 'Cancelled', 'TimedOut', 'Interrupted')),
    revision INTEGER NOT NULL CHECK (revision > 0),
    actor_user_id INTEGER NOT NULL DEFAULT 0,
    actor_token_id INTEGER NOT NULL DEFAULT 0,
    spec_encrypted TEXT NOT NULL,
    cancel_asked INTEGER NOT NULL DEFAULT 0 CHECK (cancel_asked IN (0, 1)),
    conditions TEXT NOT NULL DEFAULT '[]',
    created_at TEXT NOT NULL,
    started_at TEXT,
    finished_at TEXT
);
CREATE INDEX idx_operations_workspace_created ON operations(workspace_id, created_at DESC, id DESC);
CREATE INDEX idx_operations_state_created ON operations(state, created_at, id);

INSERT INTO operations SELECT * FROM keep_operations;
INSERT INTO operation_targets SELECT * FROM keep_operation_targets;
INSERT INTO operation_agent_commands SELECT * FROM keep_operation_agent_commands;

DROP TABLE keep_operations;
DROP TABLE keep_operation_targets;
DROP TABLE keep_operation_agent_commands;

CREATE TABLE operation_approvals (
    operation_id TEXT PRIMARY KEY REFERENCES operations(id) ON DELETE CASCADE,
    expires_at TEXT NOT NULL,
    decision TEXT NOT NULL DEFAULT '' CHECK (decision IN ('', 'approved', 'rejected', 'expired')),
    decided_by_user_id INTEGER NOT NULL DEFAULT 0,
    decided_at TEXT
);
