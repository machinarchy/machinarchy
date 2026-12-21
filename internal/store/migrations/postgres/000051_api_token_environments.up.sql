-- The environment allow-list of an API token (103.5, ADR-111 §5). A token that is
-- not environment_scoped sees every environment. A scoped token whose listed
-- environments were all deleted keeps its flag and sees none, never all.
ALTER TABLE api_tokens ADD COLUMN environment_scoped BOOLEAN NOT NULL DEFAULT FALSE;
CREATE TABLE api_token_environments (
    token_id BIGINT NOT NULL REFERENCES api_tokens(id) ON DELETE CASCADE,
    environment_id BIGINT NOT NULL REFERENCES environments(id) ON DELETE CASCADE,
    role TEXT NOT NULL CHECK (role IN ('operator', 'reader')),
    PRIMARY KEY (token_id, environment_id)
);
CREATE INDEX idx_api_token_environments_environment ON api_token_environments(environment_id);
