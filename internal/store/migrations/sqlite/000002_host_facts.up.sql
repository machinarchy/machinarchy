-- The latest facts each managed host reported about itself: observations,
-- never desired state. collected_at_ns is Unix nanoseconds; facts is JSON.
CREATE TABLE managed_host_facts (
    host_id TEXT PRIMARY KEY REFERENCES managed_hosts(id) ON DELETE CASCADE,
    workspace_id INTEGER NOT NULL,
    collected_at_ns INTEGER NOT NULL,
    facts TEXT NOT NULL
);
