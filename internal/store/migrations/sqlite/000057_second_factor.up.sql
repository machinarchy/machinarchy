-- The second factor of an account (ADR-123).

-- One row for each account that has one. key_sealed is sealed like Operation
-- data and moves with a key rotation. last_step is the newest time step whose
-- code was used, so that a code works once. wrong_codes counts since
-- wrong_since_ns; too many stop codes for the account.
CREATE TABLE second_factors (
    user_id INTEGER PRIMARY KEY REFERENCES users(id),
    workspace_id INTEGER NOT NULL REFERENCES workspaces(id),
    key_sealed TEXT NOT NULL,
    last_step BIGINT NOT NULL,
    wrong_codes INTEGER NOT NULL DEFAULT 0,
    wrong_since_ns BIGINT NOT NULL DEFAULT 0,
    created_at TEXT NOT NULL
);

-- SHA-256 of the recovery codes that were not used yet.
CREATE TABLE second_factor_recovery_codes (
    user_id INTEGER NOT NULL REFERENCES second_factors(user_id) ON DELETE CASCADE,
    code_hash TEXT NOT NULL,
    PRIMARY KEY (user_id, code_hash)
);

-- A key that was shown and waits for its first code. replaces is 1 when a code
-- of the current second factor allowed the setup.
CREATE TABLE second_factor_setups (
    user_id INTEGER PRIMARY KEY REFERENCES users(id),
    workspace_id INTEGER NOT NULL REFERENCES workspaces(id),
    session_id TEXT NOT NULL,
    key_sealed TEXT NOT NULL,
    replaces INTEGER NOT NULL,
    expires_at_ns BIGINT NOT NULL
);

-- When an owner was last removed or lost the role; NULL is never. For a time
-- after it the only owner cannot confirm changes alone.
ALTER TABLE workspaces ADD COLUMN owner_lost_at TEXT;

-- The only owner may confirm a held change with a fresh code. That is a decision
-- of its own, and note says why it was theirs to make.
CREATE TABLE operation_approvals_57 (
    operation_id TEXT PRIMARY KEY REFERENCES operations(id) ON DELETE CASCADE,
    expires_at TEXT NOT NULL,
    decision TEXT NOT NULL DEFAULT '' CHECK (decision IN ('', 'approved', 'confirmed', 'rejected', 'expired')),
    decided_by_user_id INTEGER NOT NULL DEFAULT 0,
    decided_at TEXT,
    note TEXT NOT NULL DEFAULT ''
);
INSERT INTO operation_approvals_57 (operation_id, expires_at, decision, decided_by_user_id, decided_at)
    SELECT operation_id, expires_at, decision, decided_by_user_id, decided_at FROM operation_approvals;
DROP TABLE operation_approvals;
ALTER TABLE operation_approvals_57 RENAME TO operation_approvals;
-- Empty: approved by another owner. Otherwise confirmed by the only one.
ALTER TABLE config_standing_approvals ADD COLUMN confirmed_note TEXT NOT NULL DEFAULT '';
