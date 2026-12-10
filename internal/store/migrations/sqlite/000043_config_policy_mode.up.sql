-- Whether a Config Policy revision only reports or also stops a change
-- (ADR-092 §1). Every revision that exists at upgrade only reports.
ALTER TABLE config_policy_revisions ADD COLUMN mode TEXT NOT NULL DEFAULT 'report' CHECK (mode IN ('report', 'enforce'));
