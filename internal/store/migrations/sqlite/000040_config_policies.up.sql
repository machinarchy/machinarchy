-- Config Policies (ADR-089). A revision is never edited; it holds rules, no
-- secrets.
CREATE TABLE config_policies (
    id TEXT PRIMARY KEY,
    workspace_id INTEGER NOT NULL REFERENCES workspaces(id),
    name TEXT NOT NULL,
    latest_revision INTEGER NOT NULL CHECK (latest_revision > 0),
    created_at TEXT NOT NULL,
    created_by INTEGER NOT NULL,
    UNIQUE (workspace_id, name),
    UNIQUE (workspace_id, id)
);

CREATE TABLE config_policy_revisions (
    workspace_id INTEGER NOT NULL,
    policy_id TEXT NOT NULL,
    number INTEGER NOT NULL CHECK (number > 0),
    document TEXT NOT NULL,
    sha256 TEXT NOT NULL,
    created_at TEXT NOT NULL,
    created_by INTEGER NOT NULL,
    PRIMARY KEY (policy_id, number),
    FOREIGN KEY (workspace_id, policy_id) REFERENCES config_policies(workspace_id, id) ON DELETE CASCADE
);

-- What the Config Policies said about a plan, beside the plan so that it stays
-- outside the plan hash. A plan without a row was not evaluated.
CREATE TABLE config_plan_policy_results (
    plan_id TEXT PRIMARY KEY REFERENCES config_plans(id) ON DELETE CASCADE,
    body TEXT NOT NULL
);
