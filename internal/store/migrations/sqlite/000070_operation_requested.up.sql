-- The author of this run had no right to start it and asked an owner for it
-- (ADR-139). It stands apart from the sealed spec, because the limits of one
-- person are counted over it.
ALTER TABLE operations ADD COLUMN requested INTEGER NOT NULL DEFAULT 0 CHECK (requested IN (0, 1));
CREATE INDEX operations_requested ON operations (workspace_id, actor_user_id, created_at) WHERE requested = TRUE;
