-- The latest package inventory each agent host reported: a header per host and
-- one row per package, replaced as a whole. There is no package history.
CREATE TABLE managed_host_inventories (
    host_id TEXT PRIMARY KEY REFERENCES managed_hosts(id) ON DELETE CASCADE,
    workspace_id INTEGER NOT NULL,
    collected_at_ns INTEGER NOT NULL,
    manager TEXT NOT NULL,
    truncated INTEGER NOT NULL CHECK (truncated IN (0, 1))
);
CREATE TABLE managed_host_packages (
    host_id TEXT NOT NULL REFERENCES managed_host_inventories(host_id) ON DELETE CASCADE,
    name TEXT NOT NULL,
    version TEXT NOT NULL,
    architecture TEXT NOT NULL,
    PRIMARY KEY (host_id, name, version, architecture)
);
-- The capability of a capability operation, so each system refresh finds its
-- own earlier operations. Empty on operations created before this column,
-- where the only system refresh was system.facts.
ALTER TABLE operations ADD COLUMN capability TEXT NOT NULL DEFAULT '';
