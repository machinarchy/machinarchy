package store_test

import (
	"context"
	"errors"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

// installAuditFailure makes every audit event about targetType fail, so a test
// can see that the change it belongs to is undone (120.7).
func installAuditFailure(t *testing.T, f *fixture, targetType string) {
	t.Helper()
	if f.engine == "sqlite" {
		if _, err := f.stores.DB.Exec(`CREATE TRIGGER fail_audit_` + targetType + ` BEFORE INSERT ON audit_events WHEN NEW.target_type = '` + targetType + `' BEGIN SELECT RAISE(ABORT, 'forced audit failure'); END`); err != nil {
			t.Fatal(err)
		}
		return
	}
	if _, err := f.stores.DB.Exec(`CREATE FUNCTION fail_audit_` + targetType + `_fn() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN IF NEW.target_type = '` + targetType + `' THEN RAISE EXCEPTION 'forced audit failure'; END IF; RETURN NEW; END $$`); err != nil {
		t.Fatal(err)
	}
	if _, err := f.stores.DB.Exec(`CREATE TRIGGER fail_audit_` + targetType + ` BEFORE INSERT ON audit_events FOR EACH ROW EXECUTE FUNCTION fail_audit_` + targetType + `_fn()`); err != nil {
		t.Fatal(err)
	}
}

func dropAuditFailure(t *testing.T, f *fixture, targetType string) {
	t.Helper()
	statement := `DROP TRIGGER fail_audit_` + targetType
	if f.engine != "sqlite" {
		statement += ` ON audit_events`
	}
	if _, err := f.stores.DB.Exec(statement); err != nil {
		t.Fatal(err)
	}
}

func actionEvents(t *testing.T, f *fixture, ws domain.WorkspaceID, action string) []domain.AuditEvent {
	t.Helper()
	events, err := f.stores.Audit.ListAuditEvents(context.Background(), ws, domain.AuditFilter{Action: action})
	if err != nil {
		t.Fatal(err)
	}
	return events
}

func testEnvironmentAudit(t *testing.T, f *fixture) {
	ctx := domain.WithAuditActor(context.Background(), domain.AuditActor{UserID: 1, Username: "caller", Source: "api"})
	ws := domain.DefaultWorkspaceID
	member := f.member(t, "env-audit-member", domain.RoleReader)
	staging := &domain.Environment{WorkspaceID: ws, Name: "audited-staging", Protected: true}
	if err := f.stores.Environments.CreateEnvironment(ctx, staging); err != nil {
		t.Fatal(err)
	}
	created := actionEvents(t, f, ws, domain.AuditEnvironmentCreated)
	if len(created) != 1 || created[0].TargetID != itoa(staging.ID) || created[0].Details["name"] != "audited-staging" ||
		created[0].ActorUsername != "caller" {
		t.Fatalf("environment.created events = %+v", created)
	}

	// One member role and one token scope go with the environment.
	if err := f.stores.Users.SetMemberEnvironmentRole(ctx, ws, member.ID, staging.ID, domain.RoleOperator); err != nil {
		t.Fatal(err)
	}
	expires := time.Now().Add(time.Hour)
	token := &domain.APIToken{UserID: member.ID, WorkspaceID: ws, Name: "scoped", Role: domain.RoleReader, TokenHash: strings.Repeat("e", 64),
		CreatedAt: time.Now().UTC(), ExpiresAt: &expires, Environments: []domain.TokenEnvironment{{Environment: staging.Name, Role: domain.RoleReader}}}
	if err := f.stores.Access.CreateAPIToken(ctx, token); err != nil {
		t.Fatal(err)
	}

	// A failed audit write leaves the environment, its role and its scope as they were.
	installAuditFailure(t, f, domain.AuditTargetEnvironment)
	if err := f.stores.Environments.DeleteEnvironment(ctx, ws, staging.ID); err == nil {
		t.Fatal("DeleteEnvironment passed a failing audit write")
	}
	if _, err := f.stores.Environments.GetEnvironmentByID(ctx, ws, staging.ID); err != nil {
		t.Fatalf("environment after a failed delete: %v", err)
	}
	if roles, err := f.stores.Users.MemberEnvironmentRoles(ctx, ws, member.ID); err != nil || roles[staging.ID] != domain.RoleOperator {
		t.Fatalf("member roles after a failed delete = %v, %v", roles, err)
	}
	before := len(f.environmentList(t, ws))
	if err := f.stores.Environments.CreateEnvironment(ctx, &domain.Environment{WorkspaceID: ws, Name: "never-made"}); err == nil {
		t.Fatal("CreateEnvironment passed a failing audit write")
	}
	if got := len(f.environmentList(t, ws)); got != before {
		t.Fatalf("environments after a failed create = %d, want %d", got, before)
	}
	dropAuditFailure(t, f, domain.AuditTargetEnvironment)

	if err := f.stores.Environments.DeleteEnvironment(ctx, ws, staging.ID); err != nil {
		t.Fatal(err)
	}
	deleted := actionEvents(t, f, ws, domain.AuditEnvironmentDeleted)
	if len(deleted) != 1 || deleted[0].TargetID != itoa(staging.ID) || deleted[0].Details["name"] != "audited-staging" ||
		deleted[0].Details["member_roles_removed"] != "1" || deleted[0].Details["token_scopes_removed"] != "1" ||
		deleted[0].ActorUsername != "caller" {
		t.Fatalf("environment.deleted events = %+v", deleted)
	}
	if verification, err := f.stores.Audit.VerifyAuditChain(ctx, ws); err != nil || !verification.Valid {
		t.Fatalf("VerifyAuditChain() = %+v, %v", verification, err)
	}
}

func (f *fixture) environmentList(t *testing.T, ws domain.WorkspaceID) []*domain.Environment {
	t.Helper()
	list, err := f.stores.Environments.ListEnvironments(context.Background(), ws)
	if err != nil {
		t.Fatal(err)
	}
	return list
}

func itoa(n int) string { return strconv.Itoa(n) }

// testEnvironmentDeleteRacesHost: a Host that commits between the count and
// the delete makes the delete answer "in use", not an internal error.
func testEnvironmentDeleteRacesHost(t *testing.T, f *fixture) {
	if f.engine == "sqlite" {
		t.Skip("one writer at a time on SQLite: there is no gap between the count and the delete")
	}
	ctx := context.Background()
	ws := domain.DefaultWorkspaceID
	env := &domain.Environment{WorkspaceID: ws, Name: "racy"}
	if err := f.stores.Environments.CreateEnvironment(ctx, env); err != nil {
		t.Fatal(err)
	}
	tx, err := f.stores.DB.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx, `INSERT INTO managed_hosts (id, workspace_id, environment_id, name, labels, desired_presence, access_profile_id, access_target,
		access_profile_revision, generation, revision, observed_generation, phase, conditions, created_at, updated_at)
		VALUES ('racy-host', $1, $2, 'racy-host', '{}', 'Managed', '', '{}', 0, 1, 1, 0, 'Pending', '[]', '2026-01-01T00:00:00Z', '2026-01-01T00:00:00Z')`, ws, env.ID); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- f.stores.Environments.DeleteEnvironment(ctx, ws, env.ID) }()
	select {
	case err := <-done:
		t.Fatalf("DeleteEnvironment returned before the Host committed: %v", err)
	case <-time.After(300 * time.Millisecond):
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	if err := <-done; !errors.Is(err, domain.ErrEnvironmentInUse) {
		t.Fatalf("DeleteEnvironment after a Host appeared = %v, want ErrEnvironmentInUse", err)
	}
}

// The protection is judged against the stored row: without the right to
// unprotect it stays, and so does everything else of a refused change.
func testEnvironmentUnprotect(t *testing.T, f *fixture) {
	ctx := context.Background()
	ws := f.newWorkspace(t, "unprotect")
	env := &domain.Environment{WorkspaceID: ws, Name: "guarded", Protected: true}
	if err := f.stores.Environments.CreateEnvironment(ctx, env); err != nil {
		t.Fatal(err)
	}
	yes, no := true, false
	for _, step := range []struct {
		what      string
		change    domain.EnvironmentChange
		err       error
		protected bool
		text      string
	}{
		{"unprotect without the right", domain.EnvironmentChange{Description: "a", Protected: &no}, domain.ErrEnvironmentUnprotectOwnerOnly, true, ""},
		{"field left out", domain.EnvironmentChange{Description: "b"}, nil, true, "b"},
		{"field left out by an owner", domain.EnvironmentChange{Description: "c", MayUnprotect: true}, nil, true, "c"},
		{"unprotect with the right", domain.EnvironmentChange{Description: "d", Protected: &no, MayUnprotect: true}, nil, false, "d"},
		{"false on an open one", domain.EnvironmentChange{Description: "e", Protected: &no}, nil, false, "e"},
		{"protect without the right", domain.EnvironmentChange{Description: "f", Protected: &yes}, nil, true, "f"},
	} {
		step.change.ID, step.change.WorkspaceID, step.change.Name = env.ID, ws, env.Name
		answer, err := f.stores.Environments.UpdateEnvironment(ctx, step.change)
		if !errors.Is(err, step.err) {
			t.Fatalf("%s = %v, want %v", step.what, err, step.err)
		}
		stored, err := f.stores.Environments.GetEnvironmentByID(ctx, ws, env.ID)
		if err != nil || stored.Protected != step.protected || stored.Description != step.text {
			t.Errorf("%s: stored %+v, %v", step.what, stored, err)
		}
		if step.err == nil && !reflect.DeepEqual(answer, stored) {
			t.Errorf("%s: answered %+v, stored %+v", step.what, answer, stored)
		}
	}
	if got := actionEvents(t, f, ws, domain.AuditEnvironmentProtection); len(got) != 2 {
		t.Errorf("protection events = %d, want 2: only the changes that were made", len(got))
	}
}

// A change that starts while a protection is not committed yet waits for it.
func testEnvironmentProtectRacesChange(t *testing.T, f *fixture) {
	if f.engine == "sqlite" {
		t.Skip("one writer at a time on SQLite: there is no gap between the read and the write")
	}
	ctx := context.Background()
	ws := f.newWorkspace(t, "protect-race")
	no := false
	for name, tc := range map[string]struct {
		protected *bool
		want      error
	}{"field left out": {nil, nil}, "false": {&no, domain.ErrEnvironmentUnprotectOwnerOnly}} {
		env := &domain.Environment{WorkspaceID: ws, Name: name}
		if err := f.stores.Environments.CreateEnvironment(ctx, env); err != nil {
			t.Fatal(err)
		}
		tx, err := f.stores.DB.BeginTx(ctx, nil)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = tx.Rollback() }()
		if _, err := tx.ExecContext(ctx, `UPDATE environments SET protected = TRUE WHERE id = $1`, env.ID); err != nil {
			t.Fatal(err)
		}
		done := make(chan error, 1)
		go func() {
			_, err := f.stores.Environments.UpdateEnvironment(ctx, domain.EnvironmentChange{ID: env.ID, WorkspaceID: ws, Name: name, Description: "new text", Protected: tc.protected})
			done <- err
		}()
		select {
		case err := <-done:
			t.Fatalf("%s: UpdateEnvironment returned before the protection committed: %v", name, err)
		case <-time.After(300 * time.Millisecond):
		}
		if err := tx.Commit(); err != nil {
			t.Fatal(err)
		}
		if err := <-done; !errors.Is(err, tc.want) {
			t.Errorf("%s: UpdateEnvironment = %v, want %v", name, err, tc.want)
		}
		if got, err := f.stores.Environments.GetEnvironmentByID(ctx, ws, env.ID); err != nil || !got.Protected {
			t.Errorf("%s: environment afterwards = %+v, %v; want it protected", name, got, err)
		}
	}
}

func testAccessProfileAudit(t *testing.T, f *fixture) {
	ctx := domain.WithAuditActor(context.Background(), domain.AuditActor{UserID: 1, Username: "caller", Source: "api"})
	ws := f.newWorkspace(t, "profile-audit")
	spec := resource.AccessProfileSpec{Connector: resource.ConnectorSSH, Username: "deploy", Authentication: resource.AuthenticationPassword,
		Credential: resource.SecretReference{ID: "secret-credential", Version: 1}, Enabled: true}
	profile, first, err := resource.NewAccessProfile(ws, "audited", "", spec, 1, time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	profiles := f.stores.ResourceProfiles
	if err = profiles.CreateAccessProfile(ctx, profile, first); err != nil {
		t.Fatal(err)
	}
	if _, err = profiles.UpdateAccessProfile(ctx, resource.UpdateAccessProfileCommand{WorkspaceID: ws, ID: profile.ID, ExpectedRevision: 1, Spec: spec, ActorID: 1, Now: time.Now()}); err != nil {
		t.Fatal(err)
	}
	if _, err = profiles.UpdateAccessProfile(ctx, resource.UpdateAccessProfileCommand{WorkspaceID: ws, ID: profile.ID, ExpectedRevision: 2, Spec: spec, ActorID: 1, Now: time.Now()}); err != nil {
		t.Fatal(err)
	}
	if err = profiles.DeleteAccessProfile(ctx, ws, profile.ID, 1, time.Now()); err != nil {
		t.Fatal(err)
	}
	for action, want := range map[string]int{domain.AuditAccessProfileCreated: 1, domain.AuditAccessProfileRevised: 2, domain.AuditAccessProfileDeleted: 1} {
		if got := actionEvents(t, f, ws, action); len(got) != want {
			t.Errorf("%s events = %d, want %d", action, len(got), want)
		}
	}
	if got := actionEvents(t, f, ws, domain.AuditAccessProfileDeleted); len(got) == 1 && (got[0].TargetID != string(profile.ID) || got[0].ActorUsername != "caller") {
		t.Errorf("access_profile.deleted = %+v, want the profile and the caller", got[0])
	}
	if got := actionEvents(t, f, ws, domain.AuditResourceHostUpdated); len(got) != 0 {
		t.Errorf("a profile deletion is still recorded as resource_host.updated: %+v", got)
	}
	if err = profiles.DeleteAccessProfile(ctx, ws, profile.ID, 1, time.Now()); !errors.Is(err, resource.ErrAccessProfileNotFound) {
		t.Errorf("second delete = %v, want ErrAccessProfileNotFound", err)
	}
	if verification, err := f.stores.Audit.VerifyAuditChain(ctx, ws); err != nil || !verification.Valid {
		t.Fatalf("VerifyAuditChain() = %+v, %v", verification, err)
	}
}

// testAccessProfileBindRace: binding a Host holds the profile row, so the
// profile cannot be deleted in the same moment.
func testAccessProfileBindRace(t *testing.T, f *fixture) {
	if f.engine == "sqlite" {
		t.Skip("one writer at a time on SQLite")
	}
	ctx := context.Background()
	ws := f.newWorkspace(t, "profile-bind-race")
	profile, first, err := resource.NewAccessProfile(ws, "raced", "", resource.AccessProfileSpec{Connector: resource.ConnectorSSH, Username: "deploy",
		Authentication: resource.AuthenticationPassword, Credential: resource.SecretReference{ID: "secret-credential", Version: 1}, Enabled: true}, 1, time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	if err = f.stores.ResourceProfiles.CreateAccessProfile(ctx, profile, first); err != nil {
		t.Fatal(err)
	}
	// What CreateHost does inside its transaction: take the profile row FOR SHARE.
	tx, err := f.stores.DB.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback() }()
	var one int
	if err = tx.QueryRowContext(ctx, `SELECT 1 FROM access_profiles WHERE workspace_id=$1 AND id=$2 AND deleted_at IS NULL FOR SHARE`, ws, string(profile.ID)).Scan(&one); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- f.stores.ResourceProfiles.DeleteAccessProfile(ctx, ws, profile.ID, 1, time.Now()) }()
	select {
	case err := <-done:
		t.Fatalf("DeleteAccessProfile returned while a Host was binding the profile: %v", err)
	case <-time.After(300 * time.Millisecond):
	}
	host, err := resource.NewHost(ws, 0, "binder", nil, resource.HostSpec{AccessProfileID: profile.ID}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO managed_hosts (id, workspace_id, name, labels, desired_presence, access_profile_id, access_target,
		access_profile_revision, generation, revision, observed_generation, phase, conditions, created_at, updated_at)
		VALUES ($1, $2, 'binder', '{}', 'Managed', $3, '{}', 1, 1, 1, 0, 'Pending', '[]', '2026-01-01T00:00:00Z', '2026-01-01T00:00:00Z')`, string(host.Metadata.ID), ws, string(profile.ID)); err != nil {
		t.Fatal(err)
	}
	if err = tx.Commit(); err != nil {
		t.Fatal(err)
	}
	if err = <-done; !errors.Is(err, resource.ErrConflict) {
		t.Fatalf("DeleteAccessProfile after the Host bound it = %v, want ErrConflict", err)
	}
}
