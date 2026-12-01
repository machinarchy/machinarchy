-- Audit anchors (ADR-063). The newest anchor sent to the external sink, per
-- workspace, so a restart neither repeats nor skips and anchors chain to each other.
CREATE TABLE audit_anchors (
    workspace_id INTEGER PRIMARY KEY,
    event_id INTEGER NOT NULL,
    hash TEXT NOT NULL,
    events INTEGER NOT NULL,
    checkpoint_hash TEXT NOT NULL DEFAULT '',
    anchor_hash TEXT NOT NULL,
    anchored_at TEXT NOT NULL
);
