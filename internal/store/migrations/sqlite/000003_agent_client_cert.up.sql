-- Whether the agent's last registration or lease renewal presented its TLS
-- client certificate (ADR-069).
ALTER TABLE agents ADD COLUMN client_cert BOOLEAN NOT NULL DEFAULT FALSE;
