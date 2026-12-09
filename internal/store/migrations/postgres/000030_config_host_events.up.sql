-- Hosts whose assignments are checked before their interval (vision F5): the
-- last time an agent was bound, an agent reconnected after its lease ran out,
-- or the facts of the Host changed. One row per Host, so repeated events
-- collapse into one.
CREATE TABLE config_host_events (
    host_id TEXT PRIMARY KEY REFERENCES managed_hosts(id) ON DELETE CASCADE,
    workspace_id INTEGER NOT NULL REFERENCES workspaces(id),
    occurred_at TEXT NOT NULL
);
CREATE INDEX config_host_events_workspace ON config_host_events(workspace_id, occurred_at);
