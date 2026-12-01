-- Run output retention (ADR-066). A swept target keeps its state, exit code and
-- error class; only its output is cleared, and this flag says so.
ALTER TABLE operation_targets ADD COLUMN output_expired INTEGER NOT NULL DEFAULT 0 CHECK (output_expired IN (0, 1));
