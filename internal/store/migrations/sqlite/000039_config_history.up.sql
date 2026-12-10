-- What provenance still needs after a deletion. Rows are copied here in the
-- transaction that deletes them, and only provenance reads them. They hold no
-- item content.

-- Applied plans of deleted assignments, with the Operations that applied them.
CREATE TABLE config_plan_history (
    id TEXT PRIMARY KEY,
    workspace_id INTEGER NOT NULL REFERENCES workspaces(id),
    assignment_id TEXT NOT NULL,
    body TEXT NOT NULL,
    created_at TEXT NOT NULL
);

CREATE TABLE config_apply_history (
    operation_id TEXT PRIMARY KEY,
    plan_id TEXT NOT NULL REFERENCES config_plan_history(id) ON DELETE CASCADE
);

CREATE INDEX config_apply_history_plan ON config_apply_history (plan_id);

-- Who published each revision of deleted Configurations.
CREATE TABLE configuration_revision_history (
    workspace_id INTEGER NOT NULL REFERENCES workspaces(id),
    configuration_id TEXT NOT NULL,
    number INTEGER NOT NULL,
    sha256 TEXT NOT NULL,
    created_at TEXT NOT NULL,
    created_by INTEGER NOT NULL,
    PRIMARY KEY (workspace_id, configuration_id, number)
);
