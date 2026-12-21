-- A role for one member in one environment (103.4, ADR-111). The effective role
-- there is the higher of this and the workspace role; owners need no row.
-- Rows go with the membership or the environment.
CREATE TABLE member_environment_roles (
    workspace_id INTEGER NOT NULL,
    user_id INTEGER NOT NULL,
    environment_id INTEGER NOT NULL REFERENCES environments(id) ON DELETE CASCADE,
    role TEXT NOT NULL CHECK (role IN ('operator', 'reader')),
    created_at TEXT NOT NULL,
    PRIMARY KEY (workspace_id, user_id, environment_id),
    FOREIGN KEY (workspace_id, user_id) REFERENCES workspace_memberships(workspace_id, user_id) ON DELETE CASCADE
);
CREATE INDEX idx_member_environment_roles_environment ON member_environment_roles(environment_id);
