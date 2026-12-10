-- Blast-radius limit (vision G3): the most Hosts one apply or rollout batch of
-- an assignment may change. 0 means no limit.
ALTER TABLE config_assignments ADD COLUMN max_batch_size INTEGER NOT NULL DEFAULT 0;
