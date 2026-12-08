-- The config.apply Operations created from a plan (ADR-078 §2). They are kept
-- apart from the plan's observations: one apply and one plan of an assignment
-- may run at the same time.
CREATE TABLE config_apply_operations (
    operation_id TEXT PRIMARY KEY,
    plan_id TEXT NOT NULL REFERENCES config_plans(id) ON DELETE CASCADE
);

CREATE INDEX config_apply_operations_plan ON config_apply_operations (plan_id);
