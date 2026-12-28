-- What a file brought in (ADR-128 §6): the import, its numbers with the file
-- (sealed, and emptied when it is no longer kept), and what belongs to it.
CREATE TABLE imports (
    id TEXT PRIMARY KEY,
    workspace_id BIGINT NOT NULL REFERENCES workspaces(id),
    name TEXT NOT NULL,
    latest_number BIGINT NOT NULL CHECK (latest_number >= 0),
    UNIQUE (workspace_id, name),
    UNIQUE (workspace_id, id)
);

CREATE TABLE import_numbers (
    workspace_id BIGINT NOT NULL,
    import_id TEXT NOT NULL,
    number BIGINT NOT NULL CHECK (number > 0),
    content_sealed TEXT NOT NULL,
    source TEXT NOT NULL,
    new_things BIGINT NOT NULL,
    changed_things BIGINT NOT NULL,
    created_at TEXT NOT NULL,
    created_by BIGINT NOT NULL,
    created_by_token BIGINT NOT NULL,
    PRIMARY KEY (import_id, number),
    FOREIGN KEY (workspace_id, import_id) REFERENCES imports(workspace_id, id) ON DELETE CASCADE
);

-- A thing belongs to one import at most. thing_id is the ID of a host, run
-- template, configuration or assignment, or the number of an environment.
CREATE TABLE import_things (
    workspace_id BIGINT NOT NULL,
    kind TEXT NOT NULL CHECK (kind IN ('env', 'host', 'template', 'config', 'assignment')),
    thing_id TEXT NOT NULL,
    import_id TEXT NOT NULL,
    existed BOOLEAN NOT NULL,
    tags TEXT NOT NULL,
    PRIMARY KEY (workspace_id, kind, thing_id),
    FOREIGN KEY (workspace_id, import_id) REFERENCES imports(workspace_id, id) ON DELETE CASCADE
);
CREATE INDEX import_things_import ON import_things (workspace_id, import_id);

-- What is deleted, in whatever way, belongs to no import any more.
CREATE FUNCTION leave_import() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    DELETE FROM import_things WHERE workspace_id = OLD.workspace_id AND kind = TG_ARGV[0] AND thing_id = OLD.id::TEXT;
    RETURN OLD;
END;
$$;
CREATE TRIGGER environments_leave_import AFTER DELETE ON environments
    FOR EACH ROW EXECUTE FUNCTION leave_import('env');
CREATE TRIGGER managed_hosts_leave_import AFTER DELETE ON managed_hosts
    FOR EACH ROW EXECUTE FUNCTION leave_import('host');
CREATE TRIGGER run_templates_leave_import AFTER DELETE ON run_templates
    FOR EACH ROW EXECUTE FUNCTION leave_import('template');
CREATE TRIGGER configurations_leave_import AFTER DELETE ON configurations
    FOR EACH ROW EXECUTE FUNCTION leave_import('config');
CREATE TRIGGER config_assignments_leave_import AFTER DELETE ON config_assignments
    FOR EACH ROW EXECUTE FUNCTION leave_import('assignment');
