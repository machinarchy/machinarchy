-- Host Relationships (ADR-091): from depends on to. An empty service means the
-- whole Host. Deleting a Host deletes its rows first, to audit each one.
CREATE TABLE host_relationships (
    id TEXT PRIMARY KEY,
    workspace_id INTEGER NOT NULL REFERENCES workspaces(id),
    from_host_id TEXT NOT NULL REFERENCES managed_hosts(id),
    from_service TEXT NOT NULL,
    to_host_id TEXT NOT NULL REFERENCES managed_hosts(id),
    to_service TEXT NOT NULL,
    created_at TEXT NOT NULL,
    created_by INTEGER NOT NULL,
    UNIQUE (workspace_id, from_host_id, from_service, to_host_id, to_service),
    CHECK (from_host_id <> to_host_id OR from_service <> to_service)
);
CREATE INDEX idx_host_relationships_from ON host_relationships(from_host_id);
CREATE INDEX idx_host_relationships_to ON host_relationships(to_host_id);
