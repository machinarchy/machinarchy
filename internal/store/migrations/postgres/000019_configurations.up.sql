-- Configurations (ADR-076). A revision is never updated; its document holds
-- secret references, never values (ADR-077 §4, ADR-079).
CREATE TABLE configurations (
    id TEXT PRIMARY KEY,
    workspace_id BIGINT NOT NULL REFERENCES workspaces(id),
    name TEXT NOT NULL,
    latest_revision BIGINT NOT NULL CHECK (latest_revision > 0),
    created_at TEXT NOT NULL,
    created_by BIGINT NOT NULL,
    UNIQUE (workspace_id, name),
    UNIQUE (workspace_id, id)
);

CREATE TABLE configuration_revisions (
    workspace_id BIGINT NOT NULL,
    configuration_id TEXT NOT NULL,
    number BIGINT NOT NULL CHECK (number > 0),
    document TEXT NOT NULL,
    sha256 TEXT NOT NULL,
    created_at TEXT NOT NULL,
    created_by BIGINT NOT NULL,
    PRIMARY KEY (workspace_id, configuration_id, number),
    FOREIGN KEY (workspace_id, configuration_id) REFERENCES configurations(workspace_id, id) ON DELETE CASCADE
);
CREATE FUNCTION configuration_revisions_immutable() RETURNS trigger AS $$
BEGIN
    RAISE EXCEPTION 'configuration revisions are immutable';
END;
$$ LANGUAGE plpgsql;
CREATE TRIGGER configuration_revisions_no_update BEFORE UPDATE ON configuration_revisions
    FOR EACH ROW EXECUTE FUNCTION configuration_revisions_immutable();

-- An assignment pins a revision of its own workspace, which cannot be deleted
-- while it does.
CREATE TABLE config_assignments (
    id TEXT PRIMARY KEY,
    workspace_id BIGINT NOT NULL REFERENCES workspaces(id),
    name TEXT NOT NULL,
    configuration_id TEXT NOT NULL,
    revision BIGINT NOT NULL,
    mode TEXT NOT NULL CHECK (mode IN ('detect', 'enforce')),
    targets TEXT NOT NULL,
    max_targets BIGINT NOT NULL CHECK (max_targets > 0),
    confirm_environment TEXT NOT NULL,
    accepted_hosts TEXT NOT NULL,
    resource_version BIGINT NOT NULL CHECK (resource_version > 0),
    created_at TEXT NOT NULL,
    updated_at TEXT NOT NULL,
    created_by BIGINT NOT NULL,
    updated_by BIGINT NOT NULL,
    updated_by_token BIGINT NOT NULL,
    UNIQUE (workspace_id, name),
    FOREIGN KEY (workspace_id, configuration_id, revision)
        REFERENCES configuration_revisions(workspace_id, configuration_id, number)
);

CREATE INDEX config_assignments_configuration ON config_assignments (workspace_id, configuration_id, revision);
