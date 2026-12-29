CREATE TABLE managed_host_allow_lists (
    host_id TEXT PRIMARY KEY REFERENCES managed_hosts(id) ON DELETE CASCADE,
    workspace_id INTEGER NOT NULL,
    host_generation INTEGER NOT NULL,
    service INTEGER NOT NULL,
    list_lines TEXT NOT NULL,
    seen_at_ns INTEGER NOT NULL
);
