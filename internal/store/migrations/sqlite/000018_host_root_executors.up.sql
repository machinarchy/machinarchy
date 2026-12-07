CREATE TABLE managed_host_root_executors (
    host_id TEXT PRIMARY KEY REFERENCES managed_hosts(id) ON DELETE CASCADE,
    workspace_id INTEGER NOT NULL,
    host_generation INTEGER NOT NULL,
    state TEXT NOT NULL,
    version TEXT NOT NULL,
    checked_at_ns INTEGER NOT NULL
);
