-- Scheduled runs (ADR-073). The definition is sealed: arguments may hold a
-- secret. An Operation a schedule created names it and the time it was due;
-- the unique index allows one Operation per scheduled time.
CREATE TABLE schedules (
    id TEXT PRIMARY KEY,
    workspace_id INTEGER NOT NULL REFERENCES workspaces(id),
    name TEXT NOT NULL,
    definition_sealed TEXT NOT NULL,
    enabled INTEGER NOT NULL CHECK (enabled IN (0, 1)),
    runs_as_user_id INTEGER NOT NULL,
    runs_as_token_id INTEGER NOT NULL DEFAULT 0,
    next_fire_at TEXT,
    suspended_reason TEXT NOT NULL DEFAULT '',
    last_firing TEXT NOT NULL DEFAULT '',
    revision INTEGER NOT NULL CHECK (revision > 0),
    created_at TEXT NOT NULL,
    updated_at TEXT NOT NULL,
    created_by INTEGER NOT NULL,
    UNIQUE (workspace_id, name)
);
CREATE INDEX schedules_due ON schedules (next_fire_at) WHERE next_fire_at IS NOT NULL;
ALTER TABLE operations ADD COLUMN schedule_id TEXT NOT NULL DEFAULT '';
ALTER TABLE operations ADD COLUMN scheduled_for TEXT NOT NULL DEFAULT '';
CREATE UNIQUE INDEX operations_schedule_firing ON operations (workspace_id, schedule_id, scheduled_for) WHERE schedule_id <> '';
