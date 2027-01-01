package store_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain/resource"
	"github.com/machinarchy/machinarchy/internal/secrets"
	"github.com/machinarchy/machinarchy/internal/store"
)

func testHostRootExecutor(t *testing.T, f *fixture) {
	ctx := context.Background()
	repository := f.stores.ResourceHosts.(resource.HostRootExecutorRepository)
	host, err := resource.NewHost(1, 0, "root-executor", nil, resource.HostSpec{}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if err := f.stores.ResourceHosts.CreateHost(ctx, host); err != nil {
		t.Fatal(err)
	}
	id := host.Metadata.ID
	if _, err := repository.GetHostRootExecutor(ctx, 1, id); !errors.Is(err, resource.ErrHostRootExecutorNotFound) {
		t.Fatalf("new Host = %v", err)
	}
	record := resource.HostRootExecutor{WorkspaceID: 1, HostID: id, HostGeneration: 1, State: resource.RootExecutorPresent,
		Version: "v0.4.0", CheckedAt: time.Now().UTC()}
	save := func(r resource.HostRootExecutor, want bool) {
		t.Helper()
		if changed, err := repository.SaveHostRootExecutor(ctx, r); err != nil || changed != want {
			t.Fatalf("save %+v = %v, %v; want %v", r, changed, err, want)
		}
	}
	save(record, true)
	save(record, false)
	unversioned := record
	unversioned.Version = ""
	save(unversioned, false)
	got, err := repository.GetHostRootExecutor(ctx, 1, id)
	if err != nil || got.Version != "v0.4.0" || got.State != resource.RootExecutorPresent || !got.CheckedAt.Equal(record.CheckedAt) {
		t.Fatalf("get = %+v, %v", got, err)
	}
	unversioned.State = resource.RootExecutorMissing
	save(unversioned, true)
	if got, err = repository.GetHostRootExecutor(ctx, 1, id); err != nil || got.Version != "" || got.State != resource.RootExecutorMissing {
		t.Fatalf("get = %+v, %v", got, err)
	}
	if _, err := repository.GetHostRootExecutor(ctx, 2, id); !errors.Is(err, resource.ErrHostRootExecutorNotFound) {
		t.Fatalf("another workspace = %v", err)
	}
	other := record
	other.WorkspaceID = 2
	save(other, false)
	bad := record
	bad.State = "other"
	if _, err := repository.SaveHostRootExecutor(ctx, bad); !errors.Is(err, resource.ErrInvalidResource) {
		t.Fatalf("unknown state = %v", err)
	}
}

// A database at the frozen baseline is upgraded in place and keeps its rows
// (ADR-055).
func testUpgradeFromBaseline(t *testing.T, f *fixture) {
	ctx := context.Background()
	host, err := resource.NewHost(1, 0, "kept-over-upgrade", nil, resource.HostSpec{}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if err := f.stores.ResourceHosts.CreateHost(ctx, host); err != nil {
		t.Fatal(err)
	}
	if err := f.stores.Secrets.CreateSecret(ctx, auditSecretMetadata(), auditSecretVersion(1, 1)); err != nil {
		t.Fatal(err)
	}
	// Undo everything after the baseline, as a database of release 0.8.0 is.
	for _, statement := range []string{`ALTER TABLE agents DROP COLUMN orphan_lease_ids`, `ALTER TABLE agents DROP COLUMN orphan_named_at`, `ALTER TABLE agents DROP COLUMN orphan_marked_at`, `ALTER TABLE agents DROP COLUMN shared_since`, `ALTER TABLE agents DROP COLUMN lease_address`, `ALTER TABLE agents DROP COLUMN other_address`, `ALTER TABLE agents DROP COLUMN shared_enrollment`, `ALTER TABLE agents DROP COLUMN clock_off_seconds`, `ALTER TABLE agents DROP COLUMN clock_off_at`, `ALTER TABLE agents DROP COLUMN renewal_ids`,
		sqliteOnly(f, `DROP TRIGGER environments_leave_import`), sqliteOnly(f, `DROP TRIGGER managed_hosts_leave_import`),
		sqliteOnly(f, `DROP TRIGGER run_templates_leave_import`), sqliteOnly(f, `DROP TRIGGER configurations_leave_import`), sqliteOnly(f, `DROP TRIGGER config_assignments_leave_import`),
		postgresOnly(f, `DROP FUNCTION leave_import() CASCADE`), `ALTER TABLE environments DROP COLUMN access_profile_id`, `ALTER TABLE api_tokens DROP COLUMN only_for`, `DROP TABLE import_things`, `DROP TABLE import_numbers`, `DROP TABLE imports`, `DROP TABLE last_sign_ins`, `DROP TABLE second_factor_recovery_codes`, `DROP TABLE second_factor_setups`, `DROP TABLE second_factors`, `ALTER TABLE workspaces DROP COLUMN owner_lost_at`, `ALTER TABLE operation_approvals DROP COLUMN note`, `DROP TABLE member_grants`, `DROP TABLE api_token_environments`, `DROP TABLE join_hosts`, `DROP TABLE join_tokens`, `ALTER TABLE api_tokens DROP COLUMN environment_scoped`, `DROP TABLE member_environment_roles`, `DROP TABLE config_policy_decisions`, `DROP TABLE host_relationships`, `DROP TABLE config_plan_policy_results`, `DROP TABLE config_policy_revisions`, `DROP TABLE config_policies`, `DROP TABLE config_apply_history`, `DROP TABLE config_plan_history`, `DROP TABLE configuration_revision_history`, `DROP TABLE workflow_run_plans`, `DROP TABLE workflow_run_claims`, `DROP TABLE workflow_run_results`, `DROP TABLE workflow_run_hosts`, `DROP TABLE workflow_runs`, `DROP TABLE run_template_revisions`, `DROP TABLE run_templates`, `DROP TABLE workflow_versions`, `DROP TABLE workflows`, `DROP TABLE config_rollout_hosts`, `DROP TABLE config_rollouts`, `DROP TABLE config_host_events`, `DROP TABLE config_local_runs`, `DROP TABLE config_catalogs`, `DROP TABLE config_enforcement_pauses`, `DROP TABLE config_standing_approvals`, `DROP TABLE config_enforcement_attempts`, `DROP TABLE config_enforcements`, `DROP TABLE config_reconciliations`, `DROP TABLE config_apply_operations`, `DROP TABLE config_plan_operations`, `DROP TABLE config_plans`, `DROP TABLE config_assignments`, `DROP TABLE configuration_revisions`, `DROP TABLE configurations`,
		postgresOnly(f, `DROP FUNCTION configuration_revisions_immutable()`),
		`DROP TABLE managed_host_root_executors`, `DROP TABLE managed_host_allow_lists`,
		`DROP TABLE database_defaults`, `DROP INDEX idx_operations_finished`, `DROP INDEX idx_operations_owner`,
		`DROP INDEX idx_audit_events_target`, `DROP INDEX idx_audit_events_plan`,
		`DROP INDEX idx_operation_targets_running`, `DROP INDEX idx_operations_unswept`, `ALTER TABLE operations DROP COLUMN output_swept`,
		`DROP INDEX operations_requested`, `ALTER TABLE operations DROP COLUMN requested`, `DROP INDEX operations_retry_of`, `ALTER TABLE operations DROP COLUMN retry_of`, `ALTER TABLE api_tokens DROP COLUMN last_used_at`,
		`ALTER TABLE agent_result_acks DROP COLUMN type`, `ALTER TABLE agent_result_acks DROP COLUMN input`, `ALTER TABLE secret_versions DROP COLUMN public_key`, `ALTER TABLE secret_versions DROP COLUMN fingerprint`, `ALTER TABLE secret_metadata DROP COLUMN workspace_id`, `ALTER TABLE secret_versions DROP COLUMN workspace_id`, `DELETE FROM schema_migrations WHERE version > 17`} {
		if _, err := f.stores.DB.ExecContext(ctx, statement); err != nil {
			t.Fatalf("%s: %v", statement, err)
		}
	}
	upgraded, err := store.Open(ctx, f.cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = upgraded.Close() }()
	if _, err := upgraded.ResourceHosts.GetHost(ctx, 1, host.Metadata.ID); err != nil {
		t.Fatalf("Host after the upgrade: %v", err)
	}
	if _, err := upgraded.ResourceHosts.(resource.HostRootExecutorRepository).GetHostRootExecutor(ctx, 1, host.Metadata.ID); !errors.Is(err, resource.ErrHostRootExecutorNotFound) {
		t.Fatalf("the new table = %v", err)
	}
	if list, err := upgraded.ResourceHosts.(resource.ConfigurationRepository).ListConfigurations(ctx, 1, "", 10); err != nil || len(list) != 0 {
		t.Fatalf("the configuration tables = %+v, %v", list, err)
	}
	if _, err := upgraded.Secrets.GetSecretVersion(ctx, secrets.Ref{ID: auditSecretID, Version: 1, WorkspaceID: 1}); err != nil {
		t.Fatalf("a secret after the upgrade belongs to the default workspace: %v", err)
	}
}

// sqliteOnly returns statement on SQLite and a no-op elsewhere.
func sqliteOnly(f *fixture, statement string) string {
	if f.engine == store.EnginePostgres {
		return `SELECT 1`
	}
	return statement
}

// postgresOnly returns statement on PostgreSQL and a no-op elsewhere.
func postgresOnly(f *fixture, statement string) string {
	if f.engine == store.EnginePostgres {
		return statement
	}
	return `SELECT 1`
}
