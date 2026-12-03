-- Named host groups (ADR-071): a saved selector and the groups it includes.
-- Membership is computed at resolution and not stored.
CREATE TABLE host_groups (
    id TEXT PRIMARY KEY,
    workspace_id INTEGER NOT NULL REFERENCES workspaces(id),
    name TEXT NOT NULL,
    description TEXT NOT NULL DEFAULT '',
    selector TEXT NOT NULL DEFAULT '',
    revision INTEGER NOT NULL CHECK (revision > 0),
    created_at TEXT NOT NULL,
    updated_at TEXT NOT NULL,
    created_by INTEGER NOT NULL,
    UNIQUE (workspace_id, name),
    UNIQUE (workspace_id, id)
);
-- Both ends are in one workspace; an included group cannot be deleted.
CREATE TABLE host_group_includes (
    workspace_id INTEGER NOT NULL,
    group_id TEXT NOT NULL,
    included_id TEXT NOT NULL,
    PRIMARY KEY (group_id, included_id),
    FOREIGN KEY (workspace_id, group_id) REFERENCES host_groups(workspace_id, id) ON DELETE CASCADE,
    FOREIGN KEY (workspace_id, included_id) REFERENCES host_groups(workspace_id, id),
    CHECK (group_id <> included_id)
);
CREATE INDEX host_group_includes_included ON host_group_includes (workspace_id, included_id);
