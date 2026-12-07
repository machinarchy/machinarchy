-- Configurations (ADR-076). A revision is never updated; its document holds
-- secret references, never values (ADR-077 §4, ADR-079).
CREATE TABLE configurations (
    id TEXT PRIMARY KEY,
    workspace_id INTEGER NOT NULL REFERENCES workspaces(id),
    name TEXT NOT NULL,
    latest_revision INTEGER NOT NULL CHECK (latest_revision > 0),
    created_at TEXT NOT NULL,
    created_by INTEGER NOT NULL,
    UNIQUE (workspace_id, name),
    UNIQUE (workspace_id, id)
);

CREATE TABLE configuration_revisions (
    workspace_id INTEGER NOT NULL,
    configuration_id TEXT NOT NULL,
    number INTEGER NOT NULL CHECK (number > 0),
    document TEXT NOT NULL,
    sha256 TEXT NOT NULL,
    created_at TEXT NOT NULL,
    created_by INTEGER NOT NULL,
    PRIMARY KEY (workspace_id, configuration_id, number),
    FOREIGN KEY (workspace_id, configuration_id) REFERENCES configurations(workspace_id, id) ON DELETE CASCADE
);
CREATE TRIGGER configuration_revisions_no_update BEFORE UPDATE ON configuration_revisions
BEGIN
    SELECT RAISE(ABORT, 'configuration revisions are immutable');
END;

-- An assignment pins a revision of its own workspace, which cannot be deleted
-- while it does.
CREATE TABLE config_assignments (
    id TEXT PRIMARY KEY,
    workspace_id INTEGER NOT NULL REFERENCES workspaces(id),
    name TEXT NOT NULL,
    configuration_id TEXT NOT NULL,
    revision INTEGER NOT NULL,
    mode TEXT NOT NULL CHECK (mode IN ('detect', 'enforce')),
    targets TEXT NOT NULL,
    max_targets INTEGER NOT NULL CHECK (max_targets > 0),
    confirm_environment TEXT NOT NULL,
    accepted_hosts TEXT NOT NULL,
    resource_version INTEGER NOT NULL CHECK (resource_version > 0),
    created_at TEXT NOT NULL,
    updated_at TEXT NOT NULL,
    created_by INTEGER NOT NULL,
    updated_by INTEGER NOT NULL,
    updated_by_token INTEGER NOT NULL,
    UNIQUE (workspace_id, name),
    FOREIGN KEY (workspace_id, configuration_id, revision)
        REFERENCES configuration_revisions(workspace_id, configuration_id, number)
);

CREATE INDEX config_assignments_configuration ON config_assignments (workspace_id, configuration_id, revision);
