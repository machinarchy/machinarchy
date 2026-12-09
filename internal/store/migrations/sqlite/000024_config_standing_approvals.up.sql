-- Standing approval of enforce assignments (vision F2, ADR-078 §3). One row per
-- assignment: the state an owner other than the last editor accepted. It names
-- the assignment version, the document hash and maxTargets it was bound to, and
-- for Hosts in protected environments the exact Hosts shown to the owner. It
-- holds no item content.
CREATE TABLE config_standing_approvals (
    assignment_id TEXT PRIMARY KEY REFERENCES config_assignments(id) ON DELETE CASCADE,
    workspace_id INTEGER NOT NULL REFERENCES workspaces(id),
    assignment_version INTEGER NOT NULL,
    document_sha256 TEXT NOT NULL,
    max_targets INTEGER NOT NULL,
    protected_hosts TEXT NOT NULL,
    approved_by INTEGER NOT NULL,
    approved_at TEXT NOT NULL
);
