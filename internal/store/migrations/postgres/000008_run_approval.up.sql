-- Approval step for broad or destructive runs (ADR-066). A run that needs a
-- second person's approval is stored in state PendingApproval; the worker only
-- ever looks at Queued, so it cannot start before an approval.
ALTER TABLE operations DROP CONSTRAINT operations_state_check;
ALTER TABLE operations ADD CONSTRAINT operations_state_check CHECK (state IN ('PendingApproval', 'Queued', 'Running', 'CancelRequested', 'Succeeded', 'PartiallySucceeded', 'Failed', 'Cancelled', 'TimedOut', 'Interrupted'));

CREATE TABLE operation_approvals (
    operation_id TEXT PRIMARY KEY REFERENCES operations(id) ON DELETE CASCADE,
    expires_at TEXT NOT NULL,
    decision TEXT NOT NULL DEFAULT '' CHECK (decision IN ('', 'approved', 'rejected', 'expired')),
    decided_by_user_id BIGINT NOT NULL DEFAULT 0,
    decided_at TEXT
);
