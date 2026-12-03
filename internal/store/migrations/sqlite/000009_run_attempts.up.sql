-- Attempts of a run marked with retry (ADR-072 §3); 0 for other runs.
ALTER TABLE operation_targets ADD COLUMN attempts INTEGER NOT NULL DEFAULT 0;
