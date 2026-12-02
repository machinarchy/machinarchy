-- The host binding a capability command was issued under: the binding's
-- creation time. 0 means a command without an epoch (ADR-069).
ALTER TABLE operation_agent_commands ADD COLUMN binding_ns BIGINT NOT NULL DEFAULT 0;
