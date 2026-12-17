-- Run templates (ADR-106). A revision is never edited; it holds program
-- arguments, so it is sealed like Operation data. Key rewrap replaces the
-- sealed text, which is why no trigger forbids updates. Operations keep the
-- reference they recorded when a template is deleted, so nothing points here.
CREATE TABLE run_templates (
    id TEXT PRIMARY KEY,
    workspace_id INTEGER NOT NULL REFERENCES workspaces(id),
    name TEXT NOT NULL,
    description TEXT NOT NULL,
    latest_revision INTEGER NOT NULL CHECK (latest_revision > 0),
    created_at TEXT NOT NULL,
    created_by INTEGER NOT NULL,
    UNIQUE (workspace_id, name),
    UNIQUE (workspace_id, id)
);

CREATE TABLE run_template_revisions (
    workspace_id INTEGER NOT NULL,
    template_id TEXT NOT NULL,
    number INTEGER NOT NULL CHECK (number > 0),
    definition_sealed TEXT NOT NULL,
    created_at TEXT NOT NULL,
    created_by INTEGER NOT NULL,
    PRIMARY KEY (template_id, number),
    FOREIGN KEY (workspace_id, template_id) REFERENCES run_templates(workspace_id, id) ON DELETE CASCADE
);
