-- A rollout's first batch may be a canary of this many Hosts (ADR-086 §2).
-- 0 means none, which is every rollout stored before.
ALTER TABLE config_rollouts ADD COLUMN canary_size INTEGER NOT NULL DEFAULT 0;
