-- Delivery of agent-local convergence catalogs (vision F4, ADR-080 §2).
-- Catalog commands have no Operation, so they share the queue of result
-- acknowledgements; type tells them apart and input is what they carry.
ALTER TABLE agent_result_acks ADD COLUMN type TEXT NOT NULL DEFAULT 'result.ack';
ALTER TABLE agent_result_acks ADD COLUMN input TEXT NOT NULL DEFAULT '';

-- The last command about each catalog and what the agent answered. delivery is
-- installing, installed, refused, removing or removed ('' before any command);
-- result_code says why the agent refused and stays until an answer replaces it.
ALTER TABLE config_catalogs ADD COLUMN delivery TEXT NOT NULL DEFAULT '';
ALTER TABLE config_catalogs ADD COLUMN operation_id TEXT NOT NULL DEFAULT '';
ALTER TABLE config_catalogs ADD COLUMN command_expires_at TEXT NOT NULL DEFAULT '';
ALTER TABLE config_catalogs ADD COLUMN command_delivered INTEGER NOT NULL DEFAULT 0;
ALTER TABLE config_catalogs ADD COLUMN result_code TEXT NOT NULL DEFAULT '';
CREATE INDEX config_catalogs_operation ON config_catalogs(operation_id);
