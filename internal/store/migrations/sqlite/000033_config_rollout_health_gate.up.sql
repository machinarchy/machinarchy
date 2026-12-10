-- A health gate between batches (ADR-086 §6). A delay of -1 means no gate;
-- gates holds the state of each gate that has started, as JSON.
ALTER TABLE config_rollouts ADD COLUMN health_gate_delay INTEGER NOT NULL DEFAULT -1;
ALTER TABLE config_rollouts ADD COLUMN gates TEXT NOT NULL DEFAULT '[]';
