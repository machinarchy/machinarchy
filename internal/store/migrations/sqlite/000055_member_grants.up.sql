-- Who set up an account, and when (ADR-122 §5). A row is written when an owner
-- adds an account or gives out a new activation link for it, when an invitation
-- is accepted and when a workspace role is raised. It keeps the latest time for each account and granter.
-- There is no key to workspace_memberships on purpose: the rows outlive the
-- membership, or removing an account would cut the trail an approval follows.
CREATE TABLE member_grants (
    workspace_id INTEGER NOT NULL REFERENCES workspaces(id),
    user_id INTEGER NOT NULL REFERENCES users(id),
    granted_by INTEGER NOT NULL REFERENCES users(id),
    granted_at TEXT NOT NULL,
    PRIMARY KEY (workspace_id, user_id, granted_by)
);
