-- An item whose enforcement used up its attempts while it still drifted is
-- suspended with a reason (vision F3), so the loop is reported instead of
-- silently held. An empty suspended_at means not suspended.
ALTER TABLE config_enforcement_attempts ADD COLUMN suspended_at TEXT NOT NULL DEFAULT '';
ALTER TABLE config_enforcement_attempts ADD COLUMN suspended_reason TEXT NOT NULL DEFAULT '';
