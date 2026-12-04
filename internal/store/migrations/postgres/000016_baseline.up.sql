-- Machinarchy baseline schema: the whole current schema, in one file.
--
-- During development a schema change edits this file and raises the version
-- number in its name (ADR-055). A database at any other version is refused and
-- must be recreated; raising the number is what makes that refusal happen.
--
-- Every timestamp is RFC 3339 text in UTC, identical in both dialects.

-- Accounts, environments and the audit trail.
CREATE TABLE workspaces (
    id BIGSERIAL PRIMARY KEY,
    name VARCHAR(255) NOT NULL,
    created_at TEXT NOT NULL
);
-- The single shared workspace (ADR-0003).
INSERT INTO workspaces (id, name, created_at) VALUES (1, 'default', '2026-01-01T00:00:00Z');
SELECT setval(pg_get_serial_sequence('workspaces', 'id'), 1);

CREATE TABLE users (
    id BIGSERIAL PRIMARY KEY,
    username VARCHAR(255) NOT NULL,
    email VARCHAR(320),
    password_hash TEXT NOT NULL,
    reset_token TEXT,
    reset_token_expires TEXT,
    created_at TEXT NOT NULL
);
-- Usernames and emails are unique ignoring case, as on SQLite (NOCASE).
CREATE UNIQUE INDEX idx_users_username ON users(lower(username));
CREATE UNIQUE INDEX idx_users_email ON users(lower(email));

CREATE TABLE workspace_memberships (
    workspace_id BIGINT NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    user_id BIGINT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    role TEXT NOT NULL CHECK (role IN ('owner', 'operator', 'reader')),
    created_at TEXT NOT NULL,
    PRIMARY KEY (workspace_id, user_id)
);

CREATE TABLE api_tokens (
    id BIGSERIAL PRIMARY KEY,
    user_id BIGINT NOT NULL,
    workspace_id BIGINT NOT NULL,
    name VARCHAR(100) NOT NULL,
    role TEXT NOT NULL CHECK (role IN ('operator', 'reader')),
    token_hash CHAR(64) NOT NULL UNIQUE,
    created_at TEXT NOT NULL,
    expires_at TEXT NOT NULL,
    revoked_at TEXT,
    UNIQUE (user_id, name),
    FOREIGN KEY (workspace_id, user_id) REFERENCES workspace_memberships(workspace_id, user_id) ON DELETE CASCADE
);
CREATE INDEX idx_api_tokens_workspace_user ON api_tokens(workspace_id, user_id);

CREATE TABLE environments (
    id BIGSERIAL PRIMARY KEY,
    workspace_id BIGINT NOT NULL REFERENCES workspaces(id),
    name VARCHAR(255) NOT NULL,
    description TEXT NOT NULL DEFAULT '',
    -- Protected environments (C-02): guarded calls on their hosts need the environment name confirmed.
    protected BOOLEAN NOT NULL DEFAULT FALSE,
    created_at TEXT NOT NULL
);
CREATE UNIQUE INDEX idx_environments_workspace_name ON environments(workspace_id, lower(name));

-- Every host belongs to an environment; each workspace has a "default" one.
INSERT INTO environments (workspace_id, name, description, created_at) VALUES (1, 'default', 'Default environment', '2026-01-01T00:00:00Z');

CREATE TABLE audit_events (
    id BIGSERIAL PRIMARY KEY,
    workspace_id BIGINT NOT NULL,
    occurred_at TEXT NOT NULL,
    actor_user_id BIGINT NOT NULL DEFAULT 0,
    actor_username TEXT NOT NULL DEFAULT '',
    actor_token_id BIGINT NOT NULL DEFAULT 0,
    request_id TEXT NOT NULL DEFAULT '',
    source TEXT NOT NULL DEFAULT '',
    action TEXT NOT NULL,
    target_type TEXT NOT NULL,
    target_id TEXT NOT NULL DEFAULT '',
    outcome TEXT NOT NULL DEFAULT 'success',
    details TEXT NOT NULL DEFAULT '{}',
    prev_hash TEXT NOT NULL,
    hash TEXT NOT NULL
);
CREATE INDEX idx_audit_events_workspace ON audit_events(workspace_id, id);
CREATE INDEX idx_audit_events_action ON audit_events(workspace_id, action, id);
CREATE FUNCTION audit_events_immutable() RETURNS trigger AS $$
BEGIN
    RAISE EXCEPTION 'audit events are append-only';
END;
$$ LANGUAGE plpgsql;
CREATE TRIGGER audit_events_no_update BEFORE UPDATE ON audit_events
    FOR EACH ROW EXECUTE FUNCTION audit_events_immutable();
-- Audit retention (ADR-061). A checkpoint records the hash of the newest event
-- removed by an owner's prune, so verification of the retained chain starts
-- from it. Checkpoints are append-only. Events may be deleted only at or below
-- a checkpoint of their workspace, which the prune writes in the same
-- transaction before it deletes.
CREATE TABLE audit_checkpoints (
    id BIGSERIAL PRIMARY KEY,
    workspace_id BIGINT NOT NULL,
    last_event_id BIGINT NOT NULL,
    last_hash TEXT NOT NULL,
    events_removed BIGINT NOT NULL,
    actor_user_id BIGINT NOT NULL DEFAULT 0,
    created_at TEXT NOT NULL,
    UNIQUE (workspace_id, last_event_id)
);
CREATE FUNCTION audit_checkpoints_immutable() RETURNS trigger AS $$
BEGIN
    RAISE EXCEPTION 'audit checkpoints are append-only';
END;
$$ LANGUAGE plpgsql;
CREATE TRIGGER audit_checkpoints_no_update BEFORE UPDATE ON audit_checkpoints
    FOR EACH ROW EXECUTE FUNCTION audit_checkpoints_immutable();
CREATE TRIGGER audit_checkpoints_no_delete BEFORE DELETE ON audit_checkpoints
    FOR EACH ROW EXECUTE FUNCTION audit_checkpoints_immutable();

CREATE FUNCTION audit_events_guard_delete() RETURNS trigger AS $$
BEGIN
    IF EXISTS (SELECT 1 FROM audit_checkpoints c
               WHERE c.workspace_id = OLD.workspace_id AND OLD.id <= c.last_event_id) THEN
        RETURN OLD;
    END IF;
    RAISE EXCEPTION 'audit events are append-only';
END;
$$ LANGUAGE plpgsql;
CREATE TRIGGER audit_events_no_delete BEFORE DELETE ON audit_events
    FOR EACH ROW EXECUTE FUNCTION audit_events_guard_delete();

-- Member onboarding tokens (ADR-060). Only the SHA-256 hash of a token is
-- stored. kind 'invite' is an emailed invitation; 'add' is reserved for the
-- owner-added user flow (step 2.4).
CREATE TABLE member_onboarding (
    id BIGSERIAL PRIMARY KEY,
    workspace_id BIGINT NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    kind TEXT NOT NULL CHECK (kind IN ('invite', 'add')),
    token_hash TEXT NOT NULL UNIQUE,
    email VARCHAR(320),
    username VARCHAR(255),
    role TEXT NOT NULL CHECK (role IN ('operator', 'reader')),
    created_by BIGINT REFERENCES users(id) ON DELETE SET NULL,
    created_at TEXT NOT NULL,
    expires_at TEXT NOT NULL
);

CREATE UNIQUE INDEX idx_member_onboarding_invite_email
    ON member_onboarding(workspace_id, lower(email)) WHERE kind = 'invite';

-- Audit anchors (ADR-063). The newest anchor sent to the external sink, per
-- workspace, so a restart neither repeats nor skips and anchors chain to each other.
CREATE TABLE audit_anchors (
    workspace_id BIGINT PRIMARY KEY,
    event_id BIGINT NOT NULL,
    hash TEXT NOT NULL,
    events BIGINT NOT NULL,
    checkpoint_hash TEXT NOT NULL DEFAULT '',
    anchor_hash TEXT NOT NULL,
    anchored_at TEXT NOT NULL
);

-- Managed resources: hosts, operations and their targets.
CREATE UNIQUE INDEX idx_environments_workspace_id_id ON environments(workspace_id, id);
CREATE TABLE managed_hosts (
    id TEXT PRIMARY KEY,
    workspace_id BIGINT NOT NULL REFERENCES workspaces(id),
    environment_id BIGINT,
    name VARCHAR(255) NOT NULL,
    labels TEXT NOT NULL DEFAULT '{}',
    desired_presence TEXT NOT NULL CHECK (desired_presence IN ('Managed', 'Absent')),
    access_profile_id TEXT NOT NULL DEFAULT '',
    access_profile_revision BIGINT NOT NULL DEFAULT 0,
    access_target TEXT NOT NULL DEFAULT '{}',
    generation BIGINT NOT NULL CHECK (generation > 0),
    revision BIGINT NOT NULL CHECK (revision > 0),
    observed_generation BIGINT NOT NULL DEFAULT 0 CHECK (observed_generation >= 0),
    phase TEXT NOT NULL CHECK (phase IN ('Pending', 'Active', 'Deleting')),
    conditions TEXT NOT NULL DEFAULT '[]',
    last_observed_at TEXT,
    deletion_timestamp TEXT,
    created_at TEXT NOT NULL,
    updated_at TEXT NOT NULL,
    -- SSH host keys last seen for the Host: kept so an owner can approve them,
    -- or see what changed.
    observed_host_keys TEXT NOT NULL DEFAULT '[]',
    UNIQUE (workspace_id, name),
    FOREIGN KEY (workspace_id, environment_id) REFERENCES environments(workspace_id, id)
);
CREATE INDEX idx_managed_hosts_resync ON managed_hosts(workspace_id, phase, updated_at, id);
CREATE INDEX idx_managed_hosts_generation ON managed_hosts(workspace_id, generation, observed_generation);
-- The periodic resync pages through every Host in (workspace_id, id) order;
-- with this index each page is an index range read.
CREATE INDEX idx_managed_hosts_keyset ON managed_hosts(workspace_id, id);

CREATE TABLE operations (
    id TEXT PRIMARY KEY,
    workspace_id BIGINT NOT NULL REFERENCES workspaces(id),
    -- The task the Operation runs (ADR-081). Its input is in spec_encrypted.
    task_name TEXT NOT NULL CHECK (task_name <> ''),
    state TEXT NOT NULL CHECK (state IN ('PendingApproval', 'Queued', 'Running', 'CancelRequested', 'Succeeded', 'PartiallySucceeded', 'Failed', 'Cancelled', 'TimedOut', 'Interrupted')),
    revision BIGINT NOT NULL CHECK (revision > 0),
    actor_user_id BIGINT NOT NULL DEFAULT 0,
    actor_token_id BIGINT NOT NULL DEFAULT 0,
    spec_encrypted TEXT NOT NULL,
    cancel_asked BOOLEAN NOT NULL DEFAULT FALSE,
    conditions TEXT NOT NULL DEFAULT '[]',
    created_at TEXT NOT NULL,
    started_at TEXT,
    finished_at TEXT,
    -- Idempotency keys on submit (ADR-072 §1). The fingerprint of the request is
    -- sealed like other Operation data. The key lives as long as its Operation.
    idempotency_key TEXT NOT NULL DEFAULT '',
    request_sealed TEXT NOT NULL DEFAULT '',
    -- The schedule that created the Operation and the time it was due.
    schedule_id TEXT NOT NULL DEFAULT '',
    scheduled_for TEXT NOT NULL DEFAULT '',
    -- The resource woken when the Operation finishes (ADR-074 §3).
    owner_kind TEXT NOT NULL DEFAULT '',
    owner_id TEXT NOT NULL DEFAULT ''
);
CREATE INDEX idx_operations_workspace_created ON operations(workspace_id, created_at DESC, id DESC);
CREATE INDEX idx_operations_state_created ON operations(state, created_at, id);

-- Approval step for broad or destructive runs (ADR-066): a run that needs a second
-- person's approval is stored in state PendingApproval; the worker only looks at Queued.
CREATE TABLE operation_approvals (
    operation_id TEXT PRIMARY KEY REFERENCES operations(id) ON DELETE CASCADE,
    expires_at TEXT NOT NULL,
    decision TEXT NOT NULL DEFAULT '' CHECK (decision IN ('', 'approved', 'rejected', 'expired')),
    decided_by_user_id BIGINT NOT NULL DEFAULT 0,
    decided_at TEXT
);

CREATE TABLE operation_targets (
    operation_id TEXT NOT NULL REFERENCES operations(id) ON DELETE CASCADE,
    host_id TEXT NOT NULL,
    host_generation BIGINT NOT NULL,
    display_name VARCHAR(255) NOT NULL,
    access_profile_id TEXT NOT NULL DEFAULT '',
    access_profile_revision BIGINT NOT NULL DEFAULT 0,
    state TEXT NOT NULL CHECK (state IN ('Pending', 'Running', 'Succeeded', 'Failed', 'TimedOut', 'Cancelled', 'Interrupted', 'Lost')),
    exit_code INTEGER,
    output TEXT NOT NULL DEFAULT '',
    error_class TEXT NOT NULL DEFAULT '',
    -- Detached execution: the launch handle (plain JSON: mode, unit, pid, state
    -- root, endpoint, times) and the live progress while running (encrypted
    -- like target output).
    launch TEXT NOT NULL DEFAULT '',
    live TEXT NOT NULL DEFAULT '',
    output_expired BOOLEAN NOT NULL DEFAULT FALSE,
    -- Attempts of a run marked with retry (ADR-072 §3); 0 for other runs.
    attempts INTEGER NOT NULL DEFAULT 0,
    -- Dispatch at most once (ADR-074 §3): the attempt handed to a dispatcher,
    -- 0 before any, and its lease on the remote work (0 once released).
    dispatch_attempt INTEGER NOT NULL DEFAULT 0,
    dispatch_owner TEXT NOT NULL DEFAULT '',
    dispatch_lease_ns BIGINT NOT NULL DEFAULT 0,
    PRIMARY KEY (operation_id, host_id)
);
CREATE INDEX idx_operation_targets_host ON operation_targets(host_id, operation_id);
CREATE INDEX idx_operation_targets_detached ON operation_targets(state, operation_id) WHERE launch <> '';

-- Control loop: outbox, deliveries and leases.
CREATE TABLE outbox_events (
    event_id TEXT PRIMARY KEY,
    event_type VARCHAR(128) NOT NULL,
    schema_version SMALLINT NOT NULL CHECK (schema_version > 0),
    occurred_at TEXT NOT NULL,
    producer VARCHAR(128) NOT NULL,
    workspace_id BIGINT NOT NULL REFERENCES workspaces(id),
    subject_kind VARCHAR(64) NOT NULL,
    subject_id TEXT NOT NULL,
    subject_generation BIGINT NOT NULL CHECK (subject_generation > 0),
    subject_revision BIGINT NOT NULL CHECK (subject_revision > 0),
    correlation_id VARCHAR(128) NOT NULL DEFAULT '',
    causation_id VARCHAR(128) NOT NULL DEFAULT '',
    actor_user_id BIGINT,
    actor_token_id BIGINT,
    payload TEXT NOT NULL,
    created_at TEXT NOT NULL
);
CREATE INDEX idx_outbox_subject ON outbox_events(workspace_id, subject_kind, subject_id, subject_revision);
CREATE INDEX idx_outbox_created ON outbox_events(created_at, event_id);

CREATE TABLE outbox_deliveries (
    event_id TEXT NOT NULL REFERENCES outbox_events(event_id) ON DELETE CASCADE,
    consumer_group VARCHAR(64) NOT NULL,
    attempts INTEGER NOT NULL DEFAULT 0 CHECK (attempts >= 0),
    available_at_ns BIGINT NOT NULL,
    lease_owner VARCHAR(128) NOT NULL DEFAULT '',
    lease_expires_at_ns BIGINT NOT NULL DEFAULT 0,
    delivered_at_ns BIGINT NOT NULL DEFAULT 0,
    quarantined_at_ns BIGINT NOT NULL DEFAULT 0,
    last_error_class VARCHAR(128) NOT NULL DEFAULT '',
    PRIMARY KEY (event_id, consumer_group)
);
CREATE INDEX idx_outbox_delivery_poll ON outbox_deliveries(consumer_group, delivered_at_ns, quarantined_at_ns, available_at_ns, lease_expires_at_ns);

CREATE TABLE resource_leases (
    resource_kind VARCHAR(64) NOT NULL,
    workspace_id BIGINT NOT NULL REFERENCES workspaces(id),
    resource_id TEXT NOT NULL,
    owner_id VARCHAR(128) NOT NULL,
    fencing_token BIGINT NOT NULL CHECK (fencing_token > 0),
    expires_at_ns BIGINT NOT NULL,
    PRIMARY KEY (resource_kind, workspace_id, resource_id)
);

-- Runtime configuration and the Secret Store.
CREATE TABLE runtime_config_revisions (
    revision BIGINT PRIMARY KEY CHECK (revision > 0),
    schema_version INTEGER NOT NULL CHECK (schema_version > 0),
    document TEXT NOT NULL,
    checksum VARCHAR(64) NOT NULL,
    created_at TEXT NOT NULL,
    created_by BIGINT NOT NULL DEFAULT 0,
    change_note VARCHAR(512) NOT NULL DEFAULT ''
);
CREATE TABLE runtime_config_head (
    id SMALLINT PRIMARY KEY CHECK (id = 1),
    revision BIGINT NOT NULL REFERENCES runtime_config_revisions(revision)
);
CREATE TABLE runtime_config_process_status (
    process_id VARCHAR(128) PRIMARY KEY,
    role VARCHAR(64) NOT NULL,
    applied_revision BIGINT NOT NULL DEFAULT 0,
    attempted_revision BIGINT NOT NULL DEFAULT 0,
    last_success TEXT,
    last_error_class VARCHAR(128) NOT NULL DEFAULT '',
    heartbeat TEXT NOT NULL,
    -- The revision the process read at startup: its restart-required settings
    -- come from it until the next restart.
    started_revision BIGINT NOT NULL DEFAULT 0
);
CREATE INDEX idx_runtime_config_status_heartbeat ON runtime_config_process_status(heartbeat);

CREATE TABLE secret_metadata (
    id TEXT PRIMARY KEY,
    name VARCHAR(128) NOT NULL UNIQUE,
    description VARCHAR(512) NOT NULL DEFAULT '',
    purpose VARCHAR(64) NOT NULL,
    current_version BIGINT NOT NULL CHECK (current_version > 0),
    created_at TEXT NOT NULL,
    updated_at TEXT NOT NULL,
    created_by BIGINT NOT NULL,
    retired_at TEXT
);
CREATE TABLE secret_versions (
    secret_id TEXT NOT NULL REFERENCES secret_metadata(id),
    version BIGINT NOT NULL CHECK (version > 0),
    key_id VARCHAR(128) NOT NULL,
    wrapped_dek BYTEA NOT NULL,
    ciphertext BYTEA NOT NULL,
    created_at TEXT NOT NULL,
    created_by BIGINT NOT NULL,
    retired_at TEXT,
    data_aad_version INTEGER NOT NULL DEFAULT 1 CHECK (data_aad_version > 0),
    data_aad_key_id VARCHAR(128) NOT NULL DEFAULT '',
    PRIMARY KEY (secret_id, version)
);
CREATE INDEX idx_secret_versions_created ON secret_versions(secret_id, created_at DESC);
CREATE TABLE management_audit_events (
    id BIGSERIAL PRIMARY KEY,
    occurred_at TEXT NOT NULL,
    actor_user_id BIGINT NOT NULL DEFAULT 0,
    action VARCHAR(128) NOT NULL,
    target_type VARCHAR(64) NOT NULL,
    target_id TEXT NOT NULL DEFAULT '',
    details TEXT NOT NULL DEFAULT '{}'
);
CREATE INDEX idx_management_audit_target ON management_audit_events(target_type, target_id, id DESC);

-- Access Profiles.
CREATE TABLE access_profiles (
    id TEXT PRIMARY KEY,
    workspace_id BIGINT NOT NULL REFERENCES workspaces(id),
    name VARCHAR(128) NOT NULL,
    description VARCHAR(512) NOT NULL DEFAULT '',
    current_revision BIGINT NOT NULL CHECK(current_revision > 0),
    created_at TEXT NOT NULL,
    updated_at TEXT NOT NULL,
    created_by BIGINT NOT NULL,
    deleted_at TEXT,
    UNIQUE(workspace_id, name),
    UNIQUE(workspace_id, id)
);
CREATE TABLE access_profile_revisions (
    profile_id TEXT NOT NULL REFERENCES access_profiles(id),
    workspace_id BIGINT NOT NULL,
    revision BIGINT NOT NULL CHECK(revision > 0),
    document TEXT NOT NULL,
    checksum VARCHAR(64) NOT NULL,
    created_at TEXT NOT NULL,
    created_by BIGINT NOT NULL,
    PRIMARY KEY(profile_id, revision),
    FOREIGN KEY(workspace_id, profile_id) REFERENCES access_profiles(workspace_id, id)
);
CREATE INDEX idx_managed_hosts_access_profile ON managed_hosts(workspace_id, access_profile_id, id);

-- Access Profile integrity guards.
CREATE FUNCTION machinarchy_guard_managed_host_profile() RETURNS trigger AS $$
BEGIN
    IF NEW.access_profile_id <> '' AND NOT EXISTS (
        SELECT 1 FROM access_profiles p
        WHERE p.workspace_id = NEW.workspace_id AND p.id = NEW.access_profile_id AND p.deleted_at IS NULL
    ) THEN
        RAISE EXCEPTION 'managed Host Access Profile must exist in the same workspace';
    END IF;
    RETURN NEW;
END;
$$ LANGUAGE plpgsql;

CREATE TRIGGER managed_host_profile_guard
BEFORE INSERT OR UPDATE OF workspace_id, access_profile_id ON managed_hosts
FOR EACH ROW EXECUTE FUNCTION machinarchy_guard_managed_host_profile();

CREATE FUNCTION machinarchy_reject_access_profile_revision_mutation() RETURNS trigger AS $$
BEGIN
    RAISE EXCEPTION 'Access Profile revisions are immutable';
END;
$$ LANGUAGE plpgsql;

CREATE TRIGGER access_profile_revision_update_guard
BEFORE UPDATE OR DELETE ON access_profile_revisions
FOR EACH ROW EXECUTE FUNCTION machinarchy_reject_access_profile_revision_mutation();

CREATE FUNCTION machinarchy_guard_access_profile_delete() RETURNS trigger AS $$
BEGIN
    IF NEW.deleted_at IS NOT NULL AND OLD.deleted_at IS NULL AND EXISTS (
        SELECT 1 FROM managed_hosts h WHERE h.workspace_id = OLD.workspace_id AND h.access_profile_id = OLD.id
    ) THEN
        RAISE EXCEPTION 'referenced Access Profiles cannot be deleted';
    END IF;
    RETURN NEW;
END;
$$ LANGUAGE plpgsql;

CREATE TRIGGER access_profile_delete_reference_guard
BEFORE UPDATE OF deleted_at ON access_profiles
FOR EACH ROW EXECUTE FUNCTION machinarchy_guard_access_profile_delete();

-- Host agents enrolled through the agent gateway (protocol/agentv1).
CREATE TABLE agents (
    id TEXT PRIMARY KEY,
    workspace_id BIGINT NOT NULL REFERENCES workspaces(id),
    request_id TEXT NOT NULL UNIQUE,
    public_key TEXT NOT NULL UNIQUE,
    hostname TEXT NOT NULL,
    agent_version TEXT NOT NULL,
    os TEXT NOT NULL,
    architecture TEXT NOT NULL,
    capabilities TEXT NOT NULL DEFAULT '[]',
    lease_id TEXT NOT NULL,
    lease_expires_at TEXT NOT NULL,
    registered_at TEXT NOT NULL,
    last_seen_at TEXT NOT NULL,
    revoked_at TEXT,
    -- Whether the agent's last registration or lease renewal presented its TLS
    -- client certificate (ADR-069).
    client_cert BOOLEAN NOT NULL DEFAULT FALSE
);
CREATE INDEX idx_agents_workspace ON agents(workspace_id, id);

-- Owner-issued, single-use agent enrolment tokens (AUDIT M-4). Only the
-- SHA-256 of the secret is stored. A token is consumed in the same
-- transaction that registers the agent.
CREATE TABLE agent_enrollment_tokens (
    id TEXT PRIMARY KEY,
    workspace_id BIGINT NOT NULL REFERENCES workspaces(id),
    token_hash TEXT NOT NULL UNIQUE,
    hostname TEXT,
    created_by BIGINT NOT NULL REFERENCES users(id),
    created_at TEXT NOT NULL,
    expires_at TEXT NOT NULL,
    used_at TEXT,
    used_request_id TEXT,
    used_by_agent TEXT,
    revoked_at TEXT,
    -- A per-host enrolment token binds the agent that uses it to that host.
    host_id TEXT NOT NULL DEFAULT ''
);
CREATE INDEX idx_agent_enrollment_tokens_workspace ON agent_enrollment_tokens(workspace_id, created_at);

-- Server-side login sessions (AUDIT S-08). The session JWT carries the row's
-- id; a request is accepted only while the row is active. Times are Unix
-- nanoseconds, so comparisons are exact (0 = never revoked).
CREATE TABLE user_sessions (
    id TEXT PRIMARY KEY,
    user_id BIGINT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    workspace_id BIGINT NOT NULL,
    created_at_ns BIGINT NOT NULL,
    expires_at_ns BIGINT NOT NULL,
    revoked_at_ns BIGINT NOT NULL DEFAULT 0,
    revoke_reason TEXT NOT NULL DEFAULT '',
    user_agent TEXT NOT NULL DEFAULT '',
    client_ip TEXT NOT NULL DEFAULT ''
);
CREATE INDEX idx_user_sessions_user ON user_sessions(user_id, revoked_at_ns, expires_at_ns);

-- Failed logins per account and per client network (AUDIT S-09), shared by
-- every replica. scope is 'account' or 'network'. Times are Unix nanoseconds.
CREATE TABLE login_failures (
    scope TEXT NOT NULL CHECK (scope IN ('account', 'network')),
    subject TEXT NOT NULL,
    failures INTEGER NOT NULL,
    window_started_at_ns BIGINT NOT NULL,
    blocked_until_ns BIGINT NOT NULL DEFAULT 0,
    PRIMARY KEY (scope, subject)
);

-- Controller signing keys for the agent gateway (AUDIT M-3, Phase 16). The
-- private seed is a Secret Store secret (secret_id, secret_version); this
-- table holds only public data and the rotation state. At most one key is
-- 'active' (signs) and at most one is 'next' (announced to agents).
-- Times are Unix nanoseconds.
CREATE TABLE agent_signing_keys (
    id TEXT PRIMARY KEY,
    state TEXT NOT NULL CHECK (state IN ('next', 'active', 'retired')),
    public_key TEXT NOT NULL UNIQUE,
    secret_id TEXT NOT NULL,
    secret_version INTEGER NOT NULL,
    origin TEXT NOT NULL CHECK (origin IN ('generated', 'imported')),
    created_by INTEGER NOT NULL DEFAULT 0,
    created_at_ns BIGINT NOT NULL,
    activated_at_ns BIGINT NOT NULL DEFAULT 0,
    retired_at_ns BIGINT NOT NULL DEFAULT 0
);
CREATE UNIQUE INDEX agent_signing_keys_one_active ON agent_signing_keys (state) WHERE state = 'active';
CREATE UNIQUE INDEX agent_signing_keys_one_next ON agent_signing_keys (state) WHERE state = 'next';

-- Agent capability Operations (ADR-057).
-- Which agent serves which managed host (one each way).
CREATE TABLE agent_host_bindings (
    host_id TEXT PRIMARY KEY REFERENCES managed_hosts(id) ON DELETE CASCADE,
    workspace_id INTEGER NOT NULL REFERENCES workspaces(id),
    agent_id TEXT NOT NULL UNIQUE REFERENCES agents(id),
    token_id TEXT NOT NULL,
    bound_at_ns BIGINT NOT NULL
);

-- Commands to agents, written with the Operation's targets and published by
-- the relay (PubAck-gated, Nats-Msg-Id = command_id). Times are Unix ns.
CREATE TABLE operation_agent_commands (
    command_id TEXT PRIMARY KEY,
    operation_id TEXT NOT NULL REFERENCES operations(id) ON DELETE CASCADE,
    host_id TEXT NOT NULL,
    workspace_id INTEGER NOT NULL,
    agent_id TEXT NOT NULL,
    agent_operation_id TEXT NOT NULL,
    type TEXT NOT NULL CHECK (type IN ('operation.request', 'operation.cancel')),
    state TEXT NOT NULL CHECK (state IN ('pending', 'published', 'delivered', 'expired', 'undeliverable')),
    attempts INTEGER NOT NULL DEFAULT 0,
    next_attempt_at_ns BIGINT NOT NULL,
    created_at_ns BIGINT NOT NULL,
    expires_at_ns BIGINT NOT NULL,
    -- When a target with no terminal result becomes Lost (request rows only).
    result_due_at_ns BIGINT NOT NULL DEFAULT 0,
    published_at_ns BIGINT NOT NULL DEFAULT 0,
    -- The host binding a capability command was issued under: the binding's
    -- creation time. 0 means a command without an epoch (ADR-069).
    binding_ns BIGINT NOT NULL DEFAULT 0,
    -- Delivery bookkeeping: the database engine's claim, the sends to the
    -- agent's stream and its acknowledgement.
    claimed_by TEXT NOT NULL DEFAULT '',
    claim_until_ns BIGINT NOT NULL DEFAULT 0,
    sent_at_ns BIGINT NOT NULL DEFAULT 0,
    sends INTEGER NOT NULL DEFAULT 0,
    delivered_at_ns BIGINT NOT NULL DEFAULT 0
);
CREATE INDEX idx_operation_agent_commands_due ON operation_agent_commands(state, next_attempt_at_ns);
CREATE INDEX idx_operation_agent_commands_target ON operation_agent_commands(operation_id, host_id);
CREATE INDEX idx_operation_agent_commands_agent_op ON operation_agent_commands(agent_operation_id);
CREATE INDEX idx_operation_agent_commands_queue ON operation_agent_commands(agent_id, state, created_at_ns);

-- result.ack commands. No Operation reference: a result may belong to an
-- Operation that no longer exists. A row is deleted once delivered, expired
-- or undeliverable; a lost one only makes the agent send its result again.
CREATE TABLE agent_result_acks (
    ack_id TEXT PRIMARY KEY,
    agent_id TEXT NOT NULL,
    agent_operation_id TEXT NOT NULL,
    state TEXT NOT NULL CHECK (state IN ('pending', 'published')),
    attempts INTEGER NOT NULL DEFAULT 0,
    next_attempt_at_ns BIGINT NOT NULL,
    created_at_ns BIGINT NOT NULL,
    expires_at_ns BIGINT NOT NULL,
    claimed_by TEXT NOT NULL DEFAULT '',
    claim_until_ns BIGINT NOT NULL DEFAULT 0,
    sent_at_ns BIGINT NOT NULL DEFAULT 0,
    sends INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX idx_agent_result_acks_queue ON agent_result_acks(agent_id, state, created_at_ns);

-- The delivery engine of each running control manager: all of them must use
-- the same one (ADR-082).
CREATE TABLE agent_delivery_replicas (
    replica_id TEXT PRIMARY KEY,
    engine TEXT NOT NULL,
    heartbeat_ns BIGINT NOT NULL
);

-- Host labels as rows, so label selectors run in the database with an index
-- instead of a bounded scan in Go (AUDIT A-12). managed_hosts.labels stays the
-- source the API returns; this table mirrors it and is rewritten with it in
-- the same transaction.
CREATE TABLE managed_host_labels (
    host_id TEXT NOT NULL REFERENCES managed_hosts(id) ON DELETE CASCADE,
    workspace_id BIGINT NOT NULL,
    label_key TEXT NOT NULL,
    label_value TEXT NOT NULL,
    PRIMARY KEY (host_id, label_key)
);
CREATE INDEX idx_managed_host_labels_lookup ON managed_host_labels(workspace_id, label_key, label_value, host_id);

-- The latest facts each managed host reported about itself: observations,
-- never desired state. collected_at_ns is Unix nanoseconds; facts is JSON.
CREATE TABLE managed_host_facts (
    host_id TEXT PRIMARY KEY REFERENCES managed_hosts(id) ON DELETE CASCADE,
    workspace_id BIGINT NOT NULL,
    collected_at_ns BIGINT NOT NULL,
    facts TEXT NOT NULL
);

-- What the controller last found about the executor on each SSH host.
CREATE TABLE managed_host_executors (
    host_id TEXT PRIMARY KEY REFERENCES managed_hosts(id) ON DELETE CASCADE,
    workspace_id BIGINT NOT NULL,
    host_generation BIGINT NOT NULL,
    state TEXT NOT NULL,
    version TEXT NOT NULL,
    protocol INTEGER NOT NULL,
    checked_at_ns BIGINT NOT NULL
);

-- The changes of each managed host's reported facts, bounded per host. An entry
-- is added only when the fingerprint differs from the host's newest one.
CREATE TABLE managed_host_fact_history (
    host_id TEXT NOT NULL REFERENCES managed_hosts(id) ON DELETE CASCADE,
    workspace_id BIGINT NOT NULL,
    collected_at_ns BIGINT NOT NULL,
    fingerprint TEXT NOT NULL,
    facts TEXT NOT NULL,
    PRIMARY KEY (host_id, collected_at_ns)
);

CREATE INDEX managed_host_fact_history_age ON managed_host_fact_history (collected_at_ns);

-- The latest package inventory each agent host reported: a header per host and
-- one row per package, replaced as a whole. There is no package history.
CREATE TABLE managed_host_inventories (
    host_id TEXT PRIMARY KEY REFERENCES managed_hosts(id) ON DELETE CASCADE,
    workspace_id BIGINT NOT NULL,
    collected_at_ns BIGINT NOT NULL,
    manager TEXT NOT NULL,
    truncated INTEGER NOT NULL CHECK (truncated IN (0, 1))
);

CREATE TABLE managed_host_packages (
    host_id TEXT NOT NULL REFERENCES managed_host_inventories(host_id) ON DELETE CASCADE,
    name TEXT NOT NULL,
    version TEXT NOT NULL,
    architecture TEXT NOT NULL,
    PRIMARY KEY (host_id, name, version, architecture)
);

-- Named host groups (ADR-071): a saved selector and the groups it includes.
-- Membership is computed at resolution and not stored.
CREATE TABLE host_groups (
    id TEXT PRIMARY KEY,
    workspace_id BIGINT NOT NULL REFERENCES workspaces(id),
    name TEXT NOT NULL,
    description TEXT NOT NULL DEFAULT '',
    selector TEXT NOT NULL DEFAULT '',
    revision BIGINT NOT NULL CHECK (revision > 0),
    created_at TEXT NOT NULL,
    updated_at TEXT NOT NULL,
    created_by BIGINT NOT NULL,
    UNIQUE (workspace_id, name),
    UNIQUE (workspace_id, id)
);

-- Both ends are in one workspace; an included group cannot be deleted.
CREATE TABLE host_group_includes (
    workspace_id BIGINT NOT NULL,
    group_id TEXT NOT NULL,
    included_id TEXT NOT NULL,
    PRIMARY KEY (group_id, included_id),
    FOREIGN KEY (workspace_id, group_id) REFERENCES host_groups(workspace_id, id) ON DELETE CASCADE,
    FOREIGN KEY (workspace_id, included_id) REFERENCES host_groups(workspace_id, id),
    CHECK (group_id <> included_id)
);

CREATE INDEX host_group_includes_included ON host_group_includes (workspace_id, included_id);

CREATE UNIQUE INDEX operations_idempotency_key ON operations (workspace_id, actor_user_id, idempotency_key) WHERE idempotency_key <> '';

-- Scheduled runs (ADR-073). The definition is sealed: arguments may hold a
-- secret. An Operation a schedule created names it and the time it was due;
-- the unique index allows one Operation per scheduled time.
CREATE TABLE schedules (
    id TEXT PRIMARY KEY,
    workspace_id BIGINT NOT NULL REFERENCES workspaces(id),
    name TEXT NOT NULL,
    definition_sealed TEXT NOT NULL,
    enabled BOOLEAN NOT NULL,
    runs_as_user_id BIGINT NOT NULL,
    runs_as_token_id BIGINT NOT NULL DEFAULT 0,
    next_fire_at TEXT,
    suspended_reason TEXT NOT NULL DEFAULT '',
    last_firing TEXT NOT NULL DEFAULT '',
    revision BIGINT NOT NULL CHECK (revision > 0),
    created_at TEXT NOT NULL,
    updated_at TEXT NOT NULL,
    created_by BIGINT NOT NULL,
    UNIQUE (workspace_id, name)
);

CREATE INDEX schedules_due ON schedules (next_fire_at) WHERE next_fire_at IS NOT NULL;

CREATE UNIQUE INDEX operations_schedule_firing ON operations (workspace_id, schedule_id, scheduled_for) WHERE schedule_id <> '';
