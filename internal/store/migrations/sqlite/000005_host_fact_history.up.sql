-- The changes of each managed host's reported facts, bounded per host. An entry
-- is added only when the fingerprint differs from the host's newest one.
CREATE TABLE managed_host_fact_history (
    host_id TEXT NOT NULL REFERENCES managed_hosts(id) ON DELETE CASCADE,
    workspace_id INTEGER NOT NULL,
    collected_at_ns INTEGER NOT NULL,
    fingerprint TEXT NOT NULL,
    facts TEXT NOT NULL,
    PRIMARY KEY (host_id, collected_at_ns)
);
CREATE INDEX managed_host_fact_history_age ON managed_host_fact_history (collected_at_ns);
