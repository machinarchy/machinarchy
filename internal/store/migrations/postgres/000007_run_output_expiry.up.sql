-- Run output retention (ADR-066). A swept target keeps its state, exit code and
-- error class; only its output is cleared, and this flag says so.
ALTER TABLE operation_targets ADD COLUMN output_expired BOOLEAN NOT NULL DEFAULT FALSE;
