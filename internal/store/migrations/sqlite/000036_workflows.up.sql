-- Workflows (ADR-088). A version is never edited; its document holds program
-- arguments, so it is sealed like Operation data. Key rewrap replaces the
-- sealed text, which is why no trigger forbids updates.
CREATE TABLE workflows (
    id TEXT PRIMARY KEY,
    workspace_id INTEGER NOT NULL REFERENCES workspaces(id),
    name TEXT NOT NULL,
    latest_version INTEGER NOT NULL CHECK (latest_version > 0),
    created_at TEXT NOT NULL,
    created_by INTEGER NOT NULL,
    UNIQUE (workspace_id, name),
    UNIQUE (workspace_id, id)
);

CREATE TABLE workflow_versions (
    workspace_id INTEGER NOT NULL,
    workflow_id TEXT NOT NULL,
    number INTEGER NOT NULL CHECK (number > 0),
    definition_sealed TEXT NOT NULL,
    created_at TEXT NOT NULL,
    created_by INTEGER NOT NULL,
    PRIMARY KEY (workflow_id, number),
    FOREIGN KEY (workspace_id, workflow_id) REFERENCES workflows(workspace_id, id) ON DELETE CASCADE
);
