package store_test

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"database/sql"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
	"github.com/machinarchy/machinarchy/internal/store"
	"github.com/machinarchy/machinarchy/internal/store/txn"
)

// auditLockClass is the advisory lock class of the audit chain (accounts).
const auditLockClass = 0x4155

// lockedLog is a log that several goroutines write to.
type lockedLog struct {
	mu   sync.Mutex
	text bytes.Buffer
}

func (l *lockedLog) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.text.Write(p)
}

func (l *lockedLog) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.text.String()
}

// logged reopens the store with a log the test can read.
func (f *fixture) logged(t *testing.T) *lockedLog {
	t.Helper()
	if err := f.stores.Close(); err != nil {
		t.Fatal(err)
	}
	log := &lockedLog{}
	f.cfg.Logger = slog.New(slog.NewTextHandler(log, nil))
	f.open(t)
	return log
}

// collide starts first and then second while the workspace's audit chain is
// held, waits until each of them waits for a lock, and lets them go. What each
// of them took before its first audit event is then fixed, not a matter of luck.
func (f *fixture) collide(t *testing.T, ws domain.WorkspaceID, first, second func() error) (firstErr, secondErr error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	raw := f.raw(t)
	hold, err := raw.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = hold.Rollback() }()
	var holder int
	if err := hold.QueryRowContext(ctx, `SELECT pg_backend_pid()`).Scan(&holder); err != nil {
		t.Fatal(err)
	}
	if _, err := hold.ExecContext(ctx, `SELECT pg_advisory_xact_lock($1,$2)`, auditLockClass, ws); err != nil {
		t.Fatal(err)
	}
	waiting := func(want int) {
		t.Helper()
		for {
			var n int
			if err := f.stores.DB.QueryRowContext(ctx, `WITH RECURSIVE blocked(pid) AS (
				SELECT pid FROM pg_stat_activity WHERE $1 = ANY(pg_blocking_pids(pid))
				UNION SELECT a.pid FROM pg_stat_activity a JOIN blocked b ON b.pid = ANY(pg_blocking_pids(a.pid)))
				SELECT COUNT(*) FROM blocked`, holder).Scan(&n); err != nil {
				t.Fatalf("wait for %d blocked writers: %v", want, err)
			}
			if n >= want {
				return
			}
			time.Sleep(5 * time.Millisecond)
		}
	}
	results := [2]chan error{make(chan error, 1), make(chan error, 1)}
	for i, write := range []func() error{first, second} {
		go func() { results[i] <- write() }()
		waiting(i + 1)
	}
	if err := hold.Rollback(); err != nil {
		t.Fatal(err)
	}
	return <-results[0], <-results[1]
}

// hostWork is a workspace with Hosts that can be planned for.
type hostWork struct {
	f          *fixture
	ws         domain.WorkspaceID
	hosts      []*resource.Host
	targets    []resource.OperationTargetSpec
	assignment *resource.ConfigAssignment
	profile    resource.ID
}

func newHostWork(t *testing.T, f *fixture) *hostWork {
	t.Helper()
	ctx, now := context.Background(), time.Now().UTC()
	// The default workspace: agents enrol only there.
	w := &hostWork{f: f, ws: domain.DefaultWorkspaceID}
	profile, revision, err := resource.NewAccessProfile(w.ws, "deadlock-profile", "", resource.AccessProfileSpec{Connector: resource.ConnectorSSH,
		Username: "deploy", Authentication: resource.AuthenticationPassword, Credential: resource.SecretReference{ID: "deadlock-secret", Version: 1}, Enabled: true}, 7, now)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.stores.ResourceProfiles.CreateAccessProfile(ctx, profile, revision); err != nil {
		t.Fatal(err)
	}
	w.profile = profile.ID
	for _, name := range []string{"deadlock-a", "deadlock-b"} {
		host, err := resource.NewHost(w.ws, 0, name, nil, resource.HostSpec{AccessProfileID: profile.ID}, now)
		if err != nil {
			t.Fatal(err)
		}
		if err := f.stores.ResourceHosts.CreateHost(ctx, host); err != nil {
			t.Fatal(err)
		}
		w.hosts = append(w.hosts, host)
		w.targets = append(w.targets, resource.OperationTargetSpec{HostID: host.Metadata.ID, HostGeneration: host.Metadata.Generation,
			DisplayName: name, AccessProfileID: profile.ID, AccessProfileRevision: revision.Revision})
	}
	repository := f.stores.ResourceHosts.(resource.ConfigurationRepository)
	configuration := createConfiguration(t, repository, w.ws, "deadlock-config")
	if w.assignment, err = resource.NewConfigAssignment(w.ws, "deadlock-assignment", resource.ConfigAssignmentSpec{ConfigurationID: configuration.ID, Revision: 1,
		Targets: domain.TargetRule{All: true}, MaxTargets: 5}, 7, now); err != nil {
		t.Fatal(err)
	}
	if err := repository.CreateConfigAssignment(ctx, w.assignment); err != nil {
		t.Fatal(err)
	}
	return w
}

func (w *hostWork) plan(t *testing.T) *resource.ConfigPlan {
	t.Helper()
	plan := &resource.ConfigPlan{ID: mustID(t), WorkspaceID: w.ws, AssignmentID: w.assignment.ID, AssignmentVersion: w.assignment.ResourceVersion,
		ConfigurationID: w.assignment.ConfigurationID, Revision: 1, CreatedAt: time.Now().UTC()}
	for _, target := range w.targets {
		plan.Hosts = append(plan.Hosts, resource.ConfigPlanHost{Target: target})
	}
	return plan
}

// operations returns one Operation for each Host, as a plan has.
func (w *hostWork) operations(t *testing.T) []*resource.Operation {
	t.Helper()
	var operations []*resource.Operation
	for i := range w.targets {
		op, err := resource.NewOperation(w.ws, resource.ActorRef{UserID: 7}, resource.OperationSpec{Targets: w.targets[i : i+1],
			Task: resource.ExecTask([]string{"/bin/true"}, false, 30), Concurrency: 1}, time.Now().UTC())
		if err != nil {
			t.Fatal(err)
		}
		operations = append(operations, op)
	}
	return operations
}

// change writes one Host.
func (w *hostWork) change(i int) error {
	host := w.hosts[i].Metadata
	return w.f.stores.ResourceHosts.UpdateHostMetadata(context.Background(), resource.UpdateHostMetadataCommand{WorkspaceID: w.ws, ID: host.ID,
		ExpectedRevision: host.Revision, Name: host.Name, Labels: map[string]string{"changed": "yes"}, Now: time.Now()})
}

func (w *hostWork) deleteHost(i int) error {
	host := w.hosts[i].Metadata
	return w.f.stores.ResourceHosts.DeleteHost(context.Background(), w.ws, host.ID, host.Revision)
}

// check verifies the audit chain and how often each action is in it.
func (w *hostWork) check(t *testing.T, log *lockedLog, actions map[string]int) {
	t.Helper()
	for action, want := range actions {
		if got := w.f.auditCount(t, action); got != want {
			t.Errorf("%s was audited %d times, want %d", action, got, want)
		}
	}
	if verification, err := w.f.stores.Audit.VerifyAuditChain(context.Background(), w.ws); err != nil || !verification.Valid {
		t.Errorf("VerifyAuditChain() = %+v, %v", verification, err)
	}
	if text := log.String(); strings.Contains(text, "deadlock") {
		t.Errorf("the writers ended in a deadlock:\n%s", text)
	}
}

// besideHostChange runs a write of an Operation for each Host beside a change of
// the second Host. The change must not wait for the write while the write waits
// for it (H1). prepare returns the write and the audit events it makes.
func besideHostChange(prepare func(*testing.T, *hostWork, []*resource.Operation) (func(context.Context) error, map[string]int)) func(*testing.T, *fixture) {
	return func(t *testing.T, f *fixture) {
		if f.engine != store.EnginePostgres {
			t.Skip("SQLite has one writer")
		}
		log := f.logged(t)
		w := newHostWork(t, f)
		operations := w.operations(t)
		write, actions := prepare(t, w, operations)
		written, changed := f.collide(t, w.ws, func() error { return write(context.Background()) }, func() error { return w.change(1) })
		if written != nil || changed != nil {
			t.Fatalf("write = %v, change of its Host = %v", written, changed)
		}
		if n := countRows(t, f, `SELECT COUNT(*) FROM operations`); n != len(operations) {
			t.Errorf("%d Operations are stored, want %d", n, len(operations))
		}
		actions[domain.AuditOperationCreated], actions[domain.AuditResourceHostUpdated] = len(operations), 1
		w.check(t, log, actions)
	}
}

func planWrite(t *testing.T, w *hostWork, operations []*resource.Operation) (func(context.Context) error, map[string]int) {
	plan := w.plan(t)
	return func(ctx context.Context) error {
		return w.f.stores.ResourceHosts.(resource.ConfigurationRepository).CreateConfigPlan(ctx, plan, operations, nil)
	}, map[string]int{domain.AuditConfigAssignmentPlanned: 1}
}

// storedPlan stores a plan without Operations, to be applied.
func (w *hostWork) storedPlan(t *testing.T) *resource.ConfigPlan {
	t.Helper()
	plan := w.plan(t)
	if err := w.f.stores.ResourceHosts.(resource.ConfigurationRepository).CreateConfigPlan(context.Background(), plan, nil, nil); err != nil {
		t.Fatal(err)
	}
	return plan
}

func applyWrite(t *testing.T, w *hostWork, operations []*resource.Operation) (func(context.Context) error, map[string]int) {
	plan := w.storedPlan(t)
	return func(ctx context.Context) error {
		return w.f.stores.ResourceHosts.(resource.ConfigurationRepository).CreateConfigApply(ctx, plan, operations, nil)
	}, map[string]int{domain.AuditConfigAssignmentApplied: 1}
}

func rolloutWrite(t *testing.T, w *hostWork, operations []*resource.Operation) (func(context.Context) error, map[string]int) {
	t.Helper()
	repository := w.f.stores.ResourceHosts.(resource.ConfigRolloutRepository)
	plan := w.storedPlan(t)
	changes := map[resource.ID][]resource.ConfigRolloutItem{}
	for _, target := range w.targets {
		changes[target.HostID] = []resource.ConfigRolloutItem{{ID: "motd", Fingerprint: "seen"}}
	}
	rollout, err := resource.NewConfigRollout(w.assignment, plan, changes, resource.ConfigRolloutSettings{BatchSize: 2, FailureThreshold: 2},
		resource.ActorRef{UserID: 7}, nil, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if err := repository.CreateConfigRollout(context.Background(), plan, rollout); err != nil {
		t.Fatal(err)
	}
	rollout.ReleasedBatch = 1
	for i, operation := range operations {
		operation.OwnerKind, operation.OwnerID = resource.RolloutOwnerKind, rollout.ID
		rollout.Hosts[i].State, rollout.Hosts[i].OperationID = resource.RolloutHostReleased, operation.ID
	}
	return func(ctx context.Context) error {
		return repository.CommitConfigRollout(ctx, rollout, w.assignment.ResourceVersion, operations)
	}, map[string]int{domain.AuditConfigAssignmentRolloutReleased: 1}
}

func workflowWrite(t *testing.T, w *hostWork, operations []*resource.Operation) (func(context.Context) error, map[string]int) {
	t.Helper()
	ctx, now := context.Background(), time.Now().UTC()
	repository := w.f.stores.ResourceHosts.(resource.WorkflowRunRepository)
	workflow := mustID(t)
	if _, err := w.f.stores.DB.ExecContext(ctx, `INSERT INTO workflows(id,workspace_id,name,latest_version,created_at,created_by) VALUES($1,$2,'deadlock',1,$3,1)`,
		string(workflow), w.ws, now.Format(time.RFC3339Nano)); err != nil {
		t.Fatal(err)
	}
	run, err := resource.NewWorkflowRun(&resource.WorkflowVersion{WorkspaceID: w.ws, WorkflowID: workflow, Number: 1, SHA256: "x"}, w.targets,
		resource.WorkflowRunSettings{BatchSize: 2}, resource.ActorRef{UserID: 7}, nil, now)
	if err != nil {
		t.Fatal(err)
	}
	if err := repository.CreateWorkflowRun(ctx, run); err != nil {
		t.Fatal(err)
	}
	run.Batch = 1
	for i, operation := range operations {
		operation.OwnerKind, operation.OwnerID = resource.WorkflowRunOwnerKind, run.ID
		run.Results = append(run.Results, resource.WorkflowStepResult{StepID: "s", HostID: w.targets[i].HostID, State: resource.WorkflowStepRunning,
			OperationID: operation.ID, StartedAt: now, DueAt: now.Add(time.Minute)})
	}
	return func(ctx context.Context) error { return repository.CommitWorkflowRun(ctx, run, operations) },
		map[string]int{domain.AuditWorkflowRunBatchStarted: 1}
}

// An agent binds itself to the Host its token names while that Host is deleted.
func testRegisterAgentBesideHostDeletion(t *testing.T, f *fixture) {
	if f.engine != store.EnginePostgres {
		t.Skip("SQLite has one writer")
	}
	log := f.logged(t)
	w := newHostWork(t, f)
	ctx, now := context.Background(), time.Now().UTC()
	owner := f.member(t, "deadlock-owner", domain.RoleOwner)
	enrollment := func() resource.Enrollment {
		t.Helper()
		secret, token, err := resource.NewEnrollmentToken("", time.Hour, owner.ID, now)
		if err != nil {
			t.Fatal(err)
		}
		token.HostID = string(w.hosts[0].Metadata.ID)
		if err := f.stores.Agents.CreateEnrollmentToken(ctx, token); err != nil {
			t.Fatal(err)
		}
		return resource.Enrollment{TokenHash: resource.HashEnrollmentToken(secret), Hostname: "h"}
	}
	agent := resource.Agent{ID: "agent-deadlock", Hostname: "h", AgentVersion: "1.0.0", OS: "linux", Architecture: "amd64",
		PublicKey: ed25519.NewKeyFromSeed(bytes.Repeat([]byte{9}, 32)).Public().(ed25519.PublicKey), LeaseID: "lease",
		LeaseExpiresAt: now.Add(time.Minute), RegisteredAt: now, LastSeenAt: now}
	first := enrollment()
	registered, deleted := f.collide(t, w.ws,
		func() error {
			_, err := f.stores.Agents.RegisterAgent(ctx, agent, "req-1", first)
			return err
		},
		func() error { return w.deleteHost(0) })
	if registered != nil || deleted != nil {
		t.Fatalf("registration = %v, deletion of its Host = %v", registered, deleted)
	}
	if n := countRows(t, f, `SELECT COUNT(*) FROM agent_host_bindings`); n != 0 {
		t.Errorf("%d bindings to a deleted Host are left", n)
	}
	w.check(t, log, map[string]int{domain.AuditAgentRegistered: 1, domain.AuditAgentHostBound: 1, domain.AuditResourceHostDeleted: 1})
}

// A relationship is removed while the deletion of its Host removes it too.
func testRelationshipBesideHostDeletion(t *testing.T, f *fixture) {
	if f.engine != store.EnginePostgres {
		t.Skip("SQLite has one writer")
	}
	log := f.logged(t)
	w := newHostWork(t, f)
	ctx := context.Background()
	repository := f.stores.ResourceHosts.(resource.HostRelationshipRepository)
	relationship := newHostRelationship(t, w.ws, resource.HostRelationshipEnd{HostID: w.hosts[0].Metadata.ID}, resource.HostRelationshipEnd{HostID: w.hosts[1].Metadata.ID})
	if err := repository.CreateHostRelationship(ctx, relationship); err != nil {
		t.Fatal(err)
	}
	deleted, removed := f.collide(t, w.ws,
		func() error { return w.deleteHost(0) },
		func() error { return repository.DeleteHostRelationship(ctx, w.ws, relationship.ID) })
	if deleted != nil || !errors.Is(removed, resource.ErrHostRelationshipNotFound) {
		t.Fatalf("deletion of the Host = %v, of its relationship = %v; want it gone already", deleted, removed)
	}
	w.check(t, log, map[string]int{domain.AuditResourceHostDeleted: 1, domain.AuditHostRelationshipDeleted: 1})
}

// Facts arrive for a Host while it is deleted with everything below it.
func testFactsBesideHostDeletion(t *testing.T, f *fixture) {
	if f.engine != store.EnginePostgres {
		t.Skip("SQLite has one writer")
	}
	log := f.logged(t)
	w := newHostWork(t, f)
	ctx := context.Background()
	repository := f.stores.Operations.(resource.HostFactsRepository)
	facts := resource.HostFacts{WorkspaceID: w.ws, HostID: w.hosts[0].Metadata.ID, CollectedAt: time.Now().UTC().Add(-time.Hour),
		OSPlatform: "linux", Architecture: "amd64", LogicalCPUs: 8}
	if err := repository.SaveHostFacts(ctx, facts); err != nil {
		t.Fatal(err)
	}
	facts.CollectedAt, facts.LogicalCPUs = facts.CollectedAt.Add(time.Minute), 16
	deleted, saved := f.collide(t, w.ws,
		func() error { return w.deleteHost(0) },
		func() error { return repository.SaveHostFacts(ctx, facts) })
	if deleted != nil || saved != nil {
		t.Fatalf("deletion of the Host = %v, its facts = %v", deleted, saved)
	}
	if n := countRows(t, f, `SELECT COUNT(*) FROM managed_host_facts`) + countRows(t, f, `SELECT COUNT(*) FROM managed_host_fact_history`); n != 0 {
		t.Errorf("%d facts of a deleted Host are left", n)
	}
	w.check(t, log, map[string]int{domain.AuditResourceHostDeleted: 1})
}

// PostgreSQL ends one of two transactions that wait for each other. It runs
// again, and both are written exactly once.
func testDeadlockIsRetried(t *testing.T, f *fixture) {
	if f.engine != store.EnginePostgres {
		t.Skip("SQLite has one writer")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	w := newHostWork(t, f)
	audit := txn.AuditLast(f.stores.Users.(interface {
		AppendAudit(context.Context, *sql.Tx, domain.AuditEvent) error
	}).AppendAudit)
	log := &lockedLog{}
	var holding, writers sync.WaitGroup
	holding.Add(2)
	results := [2]error{}
	for i := range results {
		order := []string{string(w.hosts[i].Metadata.ID), string(w.hosts[1-i].Metadata.ID)}
		writers.Go(func() {
			first := true
			results[i] = txn.Run(ctx, f.stores.DB, slog.New(slog.NewTextHandler(log, nil)), "crossed update", func(ctx context.Context, tx *sql.Tx) error {
				if err := audit(ctx, tx, domain.AuditEvent{WorkspaceID: w.ws, Action: "test.crossed", TargetType: "test", TargetID: order[0]}); err != nil {
					return err
				}
				for n, id := range order {
					if _, err := tx.ExecContext(ctx, `UPDATE managed_hosts SET name=name||'x' WHERE id=$1`, id); err != nil {
						return err
					}
					if n == 0 && first { // each now has the row the other one wants
						first = false
						holding.Done()
						holding.Wait()
					}
				}
				return nil
			})
		})
	}
	writers.Wait()
	if err := errors.Join(results[:]...); err != nil {
		t.Fatal(err)
	}
	if n := countRows(t, f, `SELECT COUNT(*) FROM managed_hosts WHERE name IN ('deadlock-axx','deadlock-bxx')`); n != 2 {
		t.Errorf("%d Hosts have both changes once, want 2", n)
	}
	if n := strings.Count(log.String(), "trying again"); n != 1 {
		t.Errorf("%d retries were logged, want 1:\n%s", n, log)
	}
	w.check(t, &lockedLog{}, map[string]int{"test.crossed": 2})
}
