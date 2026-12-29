-- What a file brought in (ADR-128 §6): the import, its numbers with the file
-- (sealed, and emptied when it is no longer kept), and what belongs to it.
CREATE TABLE imports (
    id TEXT PRIMARY KEY,
    workspace_id INTEGER NOT NULL REFERENCES workspaces(id),
    name TEXT NOT NULL,
    latest_number INTEGER NOT NULL CHECK (latest_number >= 0),
    UNIQUE (workspace_id, name),
    UNIQUE (workspace_id, id)
);

CREATE TABLE import_numbers (
    workspace_id INTEGER NOT NULL,
    import_id TEXT NOT NULL,
    number INTEGER NOT NULL CHECK (number > 0),
    content_sealed TEXT NOT NULL,
    source TEXT NOT NULL,
    new_things INTEGER NOT NULL,
    changed_things INTEGER NOT NULL,
    created_at TEXT NOT NULL,
    created_by INTEGER NOT NULL,
    created_by_token INTEGER NOT NULL,
    PRIMARY KEY (import_id, number),
    FOREIGN KEY (workspace_id, import_id) REFERENCES imports(workspace_id, id) ON DELETE CASCADE
);

-- A thing belongs to one import at most. thing_id is the ID of a host, run
-- template, configuration or assignment, or the number of an environment.
CREATE TABLE import_things (
    workspace_id INTEGER NOT NULL,
    kind TEXT NOT NULL CHECK (kind IN ('env', 'host', 'template', 'config', 'assignment')),
    thing_id TEXT NOT NULL,
    import_id TEXT NOT NULL,
    existed INTEGER NOT NULL,
    tags TEXT NOT NULL,
    PRIMARY KEY (workspace_id, kind, thing_id),
    FOREIGN KEY (workspace_id, import_id) REFERENCES imports(workspace_id, id) ON DELETE CASCADE
);
CREATE INDEX import_things_import ON import_things (workspace_id, import_id);

-- What is deleted, in whatever way, belongs to no import any more.
CREATE TRIGGER environments_leave_import AFTER DELETE ON environments
BEGIN
    DELETE FROM import_things WHERE workspace_id = OLD.workspace_id AND kind = 'env' AND thing_id = CAST(OLD.id AS TEXT);
END;
CREATE TRIGGER managed_hosts_leave_import AFTER DELETE ON managed_hosts
BEGIN
    DELETE FROM import_things WHERE workspace_id = OLD.workspace_id AND kind = 'host' AND thing_id = CAST(OLD.id AS TEXT);
END;
CREATE TRIGGER run_templates_leave_import AFTER DELETE ON run_templates
BEGIN
    DELETE FROM import_things WHERE workspace_id = OLD.workspace_id AND kind = 'template' AND thing_id = CAST(OLD.id AS TEXT);
END;
CREATE TRIGGER configurations_leave_import AFTER DELETE ON configurations
BEGIN
    DELETE FROM import_things WHERE workspace_id = OLD.workspace_id AND kind = 'config' AND thing_id = CAST(OLD.id AS TEXT);
END;
CREATE TRIGGER config_assignments_leave_import AFTER DELETE ON config_assignments
BEGIN
    DELETE FROM import_things WHERE workspace_id = OLD.workspace_id AND kind = 'assignment' AND thing_id = CAST(OLD.id AS TEXT);
END;
