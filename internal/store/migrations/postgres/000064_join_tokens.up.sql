-- Join tokens (ADR-129): what lets new servers in, and which hosts came in
-- with which token. holds_name is 0 once the name may be used again.
CREATE TABLE join_tokens (
    id TEXT PRIMARY KEY,
    workspace_id INTEGER NOT NULL REFERENCES workspaces(id),
    name TEXT NOT NULL,
    holds_name INTEGER NOT NULL DEFAULT 1 CHECK (holds_name IN (0, 1)),
    token_hash TEXT NOT NULL UNIQUE,
    environment_id INTEGER NOT NULL REFERENCES environments(id) ON DELETE CASCADE,
    labels TEXT NOT NULL,
    access_profile_id TEXT NOT NULL,
    max_hosts INTEGER NOT NULL CHECK (max_hosts BETWEEN 1 AND 200),
    forget_after_seconds INTEGER NOT NULL DEFAULT 0 CHECK (forget_after_seconds >= 0),
    created_by INTEGER NOT NULL,
    -- 1 when the environment was protected at creation, so the maker confirmed it.
    protection_confirmed INTEGER NOT NULL DEFAULT 0 CHECK (protection_confirmed IN (0, 1)),
    created_at TEXT NOT NULL,
    expires_at TEXT NOT NULL,
    revoked_at TEXT,
    refused_count INTEGER NOT NULL DEFAULT 0,
    last_refused_at TEXT
);
CREATE UNIQUE INDEX join_tokens_name ON join_tokens (workspace_id, name) WHERE holds_name = 1;

-- A row goes with its host, so a token's limit counts the hosts that exist.
CREATE TABLE join_hosts (
    host_id TEXT PRIMARY KEY REFERENCES managed_hosts(id) ON DELETE CASCADE,
    workspace_id INTEGER NOT NULL REFERENCES workspaces(id),
    token_id TEXT NOT NULL REFERENCES join_tokens(id) ON DELETE CASCADE,
    host_keys TEXT NOT NULL,
    joined_at TEXT NOT NULL,
    unanswered_seconds INTEGER NOT NULL DEFAULT 0,
    checked_at TEXT
);
CREATE INDEX join_hosts_token ON join_hosts (token_id);
