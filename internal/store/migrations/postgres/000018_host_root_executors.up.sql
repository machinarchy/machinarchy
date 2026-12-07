CREATE TABLE managed_host_root_executors (
    host_id TEXT PRIMARY KEY REFERENCES managed_hosts(id) ON DELETE CASCADE,
    workspace_id BIGINT NOT NULL,
    host_generation BIGINT NOT NULL,
    state TEXT NOT NULL,
    version TEXT NOT NULL,
    checked_at_ns BIGINT NOT NULL
);
