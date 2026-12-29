CREATE TABLE managed_host_allow_lists (
    host_id TEXT PRIMARY KEY REFERENCES managed_hosts(id) ON DELETE CASCADE,
    workspace_id BIGINT NOT NULL,
    host_generation BIGINT NOT NULL,
    service INTEGER NOT NULL,
    list_lines TEXT NOT NULL,
    seen_at_ns BIGINT NOT NULL
);
