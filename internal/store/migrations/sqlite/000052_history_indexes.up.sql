-- A long history must not slow the server (109.7). Each index holds only the
-- rows its query is about, or leads straight to one.

-- The search for late agent commands, several times a second.
CREATE INDEX idx_operation_targets_running ON operation_targets(operation_id, host_id) WHERE state = 'Running';

-- The output sweep (ADR-066) looks at a finished run once. Runs that were
-- swept before this column existed are looked at one more time.
ALTER TABLE operations ADD COLUMN output_swept INTEGER NOT NULL DEFAULT 0 CHECK (output_swept IN (0, 1));
CREATE INDEX idx_operations_unswept ON operations(finished_at, id) WHERE output_swept = FALSE AND finished_at IS NOT NULL;

-- The plan an Operation observes for: the primary key starts with the plan.
CREATE INDEX idx_config_plan_operations_operation ON config_plan_operations(operation_id, plan_id);
