-- Idempotency keys on submit (ADR-072 §1). The fingerprint of the request is
-- sealed like other Operation data. The key lives as long as its Operation.
ALTER TABLE operations ADD COLUMN idempotency_key TEXT NOT NULL DEFAULT '';
ALTER TABLE operations ADD COLUMN request_sealed TEXT NOT NULL DEFAULT '';
CREATE UNIQUE INDEX operations_idempotency_key ON operations (workspace_id, actor_user_id, idempotency_key) WHERE idempotency_key <> '';
