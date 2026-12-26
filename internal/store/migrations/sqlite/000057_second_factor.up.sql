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
